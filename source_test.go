// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errBroken is what the readers of these tests fail with.
var errBroken = errors.New("broken")

// steps is a reader that gives each of its steps in turn, and io.EOF after the last one.
type steps []step

// step is what one read gives.
type step struct {
	// err is the error.
	err error
	// data holds the bytes, at most as many as the read has room for.
	data []byte
}

// readerFunc is a function that reads.
type readerFunc func(buffer []byte) (int, error)

// Read gives the next step.
func (s *steps) Read(buffer []byte) (int, error) {
	if len(*s) == 0 {
		return 0, io.EOF
	}

	next := (*s)[0]
	*s = (*s)[1:]

	return copy(buffer, next.data), next.err
}

// Read calls the function.
func (f readerFunc) Read(buffer []byte) (int, error) {
	return f(buffer)
}

// newSource returns a source that has read nothing.
func newSource(reader io.Reader) *source {
	return &source{reader: reader, err: nil, buffer: bytes.Buffer{}}
}

// TestSourceMore checks that the unused bytes keep their start while the buffer grows and moves.
func TestSourceMore(t *testing.T) {
	t.Parallel()

	data := make([]byte, 10*readSize)
	for at := range data {
		data[at] = byte(at * 7 / 5)
	}

	input := newSource(bytes.NewReader(data))
	used := 0

	for {
		window, err := input.More()
		if err != nil {
			require.Equal(t, io.EOF, err)

			break
		}

		require.True(t, bytes.HasPrefix(data[used:], window), "after %d bytes", used)

		// Half of the window is used each time, so the rest has to move.
		used += len(input.buffer.Next(len(window) / 2))
	}

	assert.Equal(t, data[used:], input.buffer.Bytes())
}

// TestSourceErrors checks that an error is given once and after the bytes that came with it, that the
// next read tries again, and that the end stays the end.
func TestSourceErrors(t *testing.T) {
	t.Parallel()

	input := newSource(&steps{{errBroken, []byte("ab")}, {nil, nil}, {nil, []byte("c")}, {errBroken, nil}, {io.EOF, []byte("d")}})

	require.NoError(t, input.fill())
	assert.Equal(t, "ab", input.buffer.String())

	err := input.fill()
	require.ErrorIs(t, err, errBroken)
	require.ErrorIs(t, err, errRead)

	require.NoError(t, input.fill())
	assert.Equal(t, "abc", input.buffer.String())
	require.ErrorIs(t, input.fill(), errBroken)

	require.NoError(t, input.fill())
	require.Equal(t, io.EOF, input.fill())
	require.Equal(t, io.EOF, input.fill())
	assert.Equal(t, "abcd", input.buffer.String())
}

// TestSourceNoProgress checks that a reader that gives nothing is given up on.
func TestSourceNoProgress(t *testing.T) {
	t.Parallel()

	input := newSource(readerFunc(func([]byte) (int, error) { return 0, nil }))

	require.ErrorIs(t, input.fill(), io.ErrNoProgress)
}

// TestSourceLimit checks that a window stops growing at the size of the largest frame.
func TestSourceLimit(t *testing.T) {
	t.Parallel()

	input := newSource(readerFunc(func(buffer []byte) (int, error) { return len(buffer), nil }))

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.GreaterOrEqual(t, input.buffer.Len(), maxFrameSize)
	assert.Less(t, input.buffer.Len(), 2*maxFrameSize)
}

// TestFindHeader checks the search for a header across reads of one byte, up to a header that the
// stream ends inside.
func TestFindHeader(t *testing.T) {
	t.Parallel()

	head := noise(1, 1, 16, 16).frame(5)
	size := len(head) - 2 - 1 - 32
	stream := slices.Concat([]byte{0xff, 0xf8, 0x00}, head[:size], []byte{0xff, 0xf8, 0x79})
	input := newSource(iotest.OneByteReader(bytes.NewReader(stream)))

	header, err := input.findHeader(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int64(5), header.Number)
	assert.Equal(t, size, header.Size)
	assert.Equal(t, head[:size], input.buffer.Bytes())

	input.buffer.Next(1)

	_, err = input.findHeader(t.Context())
	require.ErrorIs(t, err, io.EOF)
	assert.Equal(t, []byte{0xff, 0xf8, 0x79}, input.buffer.Bytes())
}

// TestFindHeaderErrors checks that a search ends with a read error or with the context.
func TestFindHeaderErrors(t *testing.T) {
	t.Parallel()

	_, err := newSource(iotest.ErrReader(errBroken)).findHeader(t.Context())
	require.ErrorIs(t, err, errBroken)

	ctx, cancel := context.WithCancel(t.Context())

	input := newSource(readerFunc(func(buffer []byte) (int, error) {
		cancel()

		return len(buffer), nil
	}))

	_, err = input.findHeader(ctx)
	require.ErrorIs(t, err, context.Canceled)
}
