// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// pattern returns bytes that show where they are from.
func pattern(size int) []byte {
	data := make([]byte, size)
	for at := range data {
		data[at] = byte(at * 7 / 5)
	}

	return data
}

// newSource returns a source that has read nothing. No marker stops its searches.
func newSource(reader io.Reader) *Source {
	made := New(context.Background(), reader)
	made.Release(0)

	return made
}

// TestSizes checks that the tests of every package go by the sizes that a source has.
func TestSizes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, readSize, flactest.ReadSize)
	assert.Equal(t, maxFrameSize, flactest.MaxFrameSize)
}

// TestSourceMore checks that the unused bytes keep their start while the buffer grows and moves.
func TestSourceMore(t *testing.T) {
	t.Parallel()

	data := pattern(10 * readSize)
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
		half := len(window) / 2
		input.Pass(half)

		used += half
	}

	assert.Equal(t, data[used:], input.Bytes())
	assert.Equal(t, int64(used), input.Place().Offset)
}

// TestSourceErrors checks that an error is given once and after the bytes that came with it, that the
// next read tries again, and that the end stays the end.
func TestSourceErrors(t *testing.T) {
	t.Parallel()

	input := newSource(&flactest.Steps{
		{Err: flactest.ErrBroken, Data: []byte("ab")},
		{Err: nil, Data: nil},
		{Err: nil, Data: []byte("c")},
		{Err: flactest.ErrBroken, Data: nil},
		{Err: io.EOF, Data: []byte("d")},
	})

	require.NoError(t, input.fill(NoLimit))
	assert.Equal(t, "ab", input.buffer.String())

	err := input.fill(NoLimit)
	require.ErrorIs(t, err, flactest.ErrBroken)
	require.ErrorIs(t, err, ErrRead)

	require.NoError(t, input.fill(NoLimit))
	assert.Equal(t, "abc", input.buffer.String())
	require.ErrorIs(t, input.fill(NoLimit), flactest.ErrBroken)

	require.NoError(t, input.fill(NoLimit))
	require.Equal(t, io.EOF, input.fill(NoLimit))
	require.Equal(t, io.EOF, input.fill(NoLimit))
	assert.Equal(t, "abcd", input.buffer.String())
}

// TestSourceNoProgress checks that a reader that gives nothing is given up on.
func TestSourceNoProgress(t *testing.T) {
	t.Parallel()

	input := newSource(flactest.ReaderFunc(func([]byte) (int, error) { return 0, nil }))

	require.ErrorIs(t, input.fill(NoLimit), io.ErrNoProgress)
}

// TestSourceLimit checks that a window stops growing at the size of the largest frame.
func TestSourceLimit(t *testing.T) {
	t.Parallel()

	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) { return len(buffer), nil }))

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.GreaterOrEqual(t, input.buffer.Len(), maxFrameSize)
	assert.Less(t, input.buffer.Len(), 2*maxFrameSize)
}

// TestSourceRelease checks that a buffer grown by a frame that looks endless is given up once its bytes are
// used, and that those left over stay.
func TestSourceRelease(t *testing.T) {
	t.Parallel()

	data := pattern(256)
	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) { return copy(buffer, data), nil }))

	input.buffer.Grow(maxKept + 1)

	require.NoError(t, input.fill(NoLimit))
	assert.Equal(t, data, input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)

	input.buffer.Grow(maxKept + 1)
	input.Pass(100)

	require.NoError(t, input.fill(NoLimit))
	assert.Equal(t, slices.Concat(data[100:], data), input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)
}

// TestSourceFile checks that a source reads a file from wherever it is moved to.
func TestSourceFile(t *testing.T) {
	t.Parallel()

	data := pattern(3 * readSize)
	file := bytes.NewReader(data)

	input, err := NewFile(t.Context(), file)
	require.NoError(t, err)
	assert.True(t, input.Seekable())
	assert.Equal(t, int64(len(data)), input.Size())

	// expect reads bytes and compares them with those of the file.
	expect := func(offset, size int) {
		t.Helper()

		got := make([]byte, size)

		_, failure := io.ReadFull(input, got)
		require.NoError(t, failure)
		assert.Equal(t, data[offset:offset+size], got)
		assert.Equal(t, int64(offset+size), input.offset+int64(input.ahead))
	}

	expect(0, 10)

	// Within the bytes at hand, and past them.
	for _, ahead := range []int{100, 2 * readSize} {
		at := int(input.offset) + input.ahead + ahead

		offset, failure := input.Seek(int64(ahead), io.SeekCurrent)
		require.NoError(t, failure)
		assert.Equal(t, int64(at), offset)
		expect(at, 20)
	}

	input.held = landmarkHeader
	input.MoveTo(timeline.Place{Offset: 5})
	assert.Equal(t, landmarkNone, input.held)
	expect(5, 10)
	expect(15, 50)

	input.MoveTo(timeline.Place{Offset: int64(len(data)) + 7})

	_, err = input.Read(make([]byte, 1))
	require.Equal(t, io.EOF, err)

	// The end of the file is not the end of the source.
	input.MoveTo(timeline.Place{Offset: int64(len(data)) - 1})
	expect(len(data)-1, 1)

	_, err = input.Seek(0, io.SeekStart)
	require.ErrorIs(t, err, errors.ErrUnsupported)

	_, err = newSource(file).Seek(1, io.SeekCurrent)
	require.ErrorIs(t, err, errors.ErrUnsupported)
}

// TestNewFile checks that a file that cannot move to its end is an error, and that a read which meets the end corrects a
// size that is too large.
func TestNewFile(t *testing.T) {
	t.Parallel()

	_, err := NewFile(t.Context(), &flactest.BrittleFile{Reader: bytes.NewReader(nil), Reads: 0, Seeks: 0})
	require.ErrorIs(t, err, flactest.ErrBroken)

	input, err := NewFile(t.Context(), io.NewSectionReader(strings.NewReader("bytes"), 0, math.MaxInt64))
	require.NoError(t, err)
	assert.Equal(t, int64(math.MaxInt64), input.Size())

	_, err = io.Copy(io.Discard, input)
	require.NoError(t, err)
	assert.Equal(t, int64(5), input.Size())
}

// TestSourceMove checks that a stream moves back only over unused bytes, and that a file which fails to move does so in
// the next read.
func TestSourceMove(t *testing.T) {
	t.Parallel()

	data := pattern(1000)
	input := newSource(bytes.NewReader(data))

	_, err := input.More()
	require.NoError(t, err)

	input.Pass(500)
	input.MoveTo(timeline.Place{Offset: 100, Sample: 0, Stream: 90})
	assert.Equal(t, int64(500), input.Place().Offset)
	assert.Equal(t, int64(500), input.Place().Stream)
	assert.Equal(t, data[500:], input.Bytes())

	// The first move finds the size.
	file, err := NewFile(t.Context(), &flactest.BrittleFile{Reader: bytes.NewReader(data), Reads: 1, Seeks: 1})
	require.NoError(t, err)

	for range 2 {
		_, err = file.More()
		require.ErrorIs(t, err, ErrRead)
		require.ErrorIs(t, err, flactest.ErrBroken)
	}
}

// TestSourceOgg checks the places of the bytes that a source gives from an Ogg file, when it holds one page and when
// it holds all of them. A source does not move by a number of bytes there.
func TestSourceOgg(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(16, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: pattern(700)})
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(head)
	places := flactest.OggPlaces(pages)
	file := slices.Concat(pages...)

	for _, ahead := range []bool{false, true} {
		// The end of the file comes with its last bytes.
		input := newSource(iotest.DataErrReader(bytes.NewReader(file)))
		input.input.file = bytes.NewReader(file)

		start := make([]byte, 4)

		_, err := io.ReadFull(input, start)
		require.NoError(t, err)
		input.Unwrap(start)
		require.NoError(t, input.err)

		_, err = input.Seek(1, io.SeekCurrent)
		require.ErrorIs(t, err, errors.ErrUnsupported)

		for err = nil; ahead && err == nil; {
			_, err = input.More()
		}

		for at := range head {
			if input.buffer.Len() == 0 {
				require.NoError(t, input.fill(NoLimit))
			}

			assert.Equal(t, int64(places[at]), input.Place().Offset, "byte %d", at)
			assert.Equal(t, head[at], input.Bytes()[0])

			// The unused bytes can go on in a later page.
			held := len(input.Bytes())
			assert.Equal(t, int64(places[at]+1), input.EndAfter(1), "byte %d", at)
			assert.Equal(t, int64(places[at+held-1]+1), input.EndAfter(held), "byte %d", at)

			input.Pass(1)
			assert.Equal(t, int64(places[at]+1), input.End().Offset, "byte %d", at)
			assert.Equal(t, int64(at+1), input.End().Stream)
		}

		require.Equal(t, io.EOF, input.fill(NoLimit))
	}
}

// TestSourceWork checks how much of an Ogg file counts as work. Each byte of the file counts once, whether it is in the
// FLAC stream or not. After a move, only the bytes from there on count again, although the source reads earlier ones.
// The video at the end counts only once, since the source does not go over it again.
func TestSourceWork(t *testing.T) {
	t.Parallel()

	pages, _ := filmed()
	audio := slices.Concat(pages[:len(pages)-1]...)
	data := slices.Concat(audio, video)

	input := openPages(t, data)
	require.NoError(t, input.fill(NoLimit))
	input.Confine(input.Place().Offset)

	// Each move goes to the byte at start, and want is the work after it. The moves share the source, so they run in
	// order.
	for _, tt := range []struct{ start, want int }{
		{len(audio) - 1, 1 + len(video)}, {0, len(audio)}, {len(pages[0]) + 1, len(audio) - len(pages[0]) - 1}, {len(data) - 1, 0},
	} {
		before := input.Work.Done

		input.MoveTo(timeline.Place{Offset: int64(tt.start)})

		for input.fill(NoLimit) == nil {
			input.Pass(input.buffer.Len())
		}

		assert.Equal(t, int64(tt.want), input.Work.Done-before, "from byte %d", tt.start)
	}
}

// TestSourceRuns checks that a frame cannot go on over an endless number of pages. The size of the reads of a native
// stream does not count.
func TestSourceRuns(t *testing.T) {
	t.Parallel()

	native := newSource(iotest.OneByteReader(bytes.NewReader(make([]byte, maxRuns+100))))

	for range maxRuns + 100 {
		_, err := native.More()
		require.NoError(t, err)
	}

	pages := bytes.Repeat(flactest.OggPacket(flactest.FLACSerial, 0, "f"), maxRuns+100)
	input := newSource(io.MultiReader(bytes.NewReader(flactest.OggPacket(flactest.FLACSerial, 0, "\xff\xf8")), bytes.NewReader(pages)))
	input.Unwrap(nil)

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.Equal(t, maxRuns+1, input.buffer.Len())
}
