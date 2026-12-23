// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenStream checks where the audio of a stream starts, whatever comes before it.
//
// Every stream also comes one byte at a time from a reader that cannot seek.
func TestOpenStream(t *testing.T) {
	t.Parallel()

	first, second := noise(1, 2, 300, 16), noise(2, 2, 200, 16)
	frames := slices.Concat(first.frame(0), second.frame(1))
	samples := slices.Concat(first.interleaved(), second.interleaved())
	info := streamInfo(48000, 1, 24)
	padding := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 7), Last: false}

	tests := []struct {
		name   string
		before []byte
	}{
		{"STREAMINFO that is wrong", info},
		{"no metadata", nil},
		{"other bytes", []byte("RIFF\xff\xf8 not a frame")},
		{"an ID3v2 tag", flactest.ID3v2{Body: 300, Footer: false}.Bytes()},
		{"start of an ID3v2 tag", []byte("ID3")},
		{"metadata without STREAMINFO", flactest.Stream(flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 99), Last: true})},
		{"metadata that leads into the audio", append([]byte(flactest.Marker), padding.Bytes()...)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := slices.Concat(tt.before, frames)

			for _, reader := range []io.Reader{
				bytes.NewReader(stream), iotest.OneByteReader(bytes.NewReader(stream)), iotest.DataErrReader(bytes.NewReader(stream)),
			} {
				decoder, err := OpenStream(t.Context(), reader)
				require.NoError(t, err)
				assert.Equal(t, Info{SampleRate: 44100, Channels: 2, BitDepth: 16}, decoder.Info())

				got, err := readAll(t, decoder, 256)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, samples, got)
			}
		})
	}
}

// TestOpen checks that a file decodes from its start, wherever the file stands.
func TestOpen(t *testing.T) {
	t.Parallel()

	made := noise(3, 1, 100, 24)
	file := bytes.NewReader(slices.Concat(streamInfo(44100, 1, 24), made.frame(0)))

	_, err := file.Seek(50, io.SeekStart)
	require.NoError(t, err)

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)

	got, err := readAll(t, decoder, 64)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.interleaved(), got)
}

// TestOpenErrors checks what each stream that cannot be opened gives.
func TestOpenErrors(t *testing.T) {
	t.Parallel()

	// A file that fails right after its metadata.
	_, err := Open(t.Context(), struct {
		io.Reader
		io.Seeker
	}{io.MultiReader(bytes.NewReader(streamInfo(44100, 2, 16)), iotest.ErrReader(errBroken)), bytes.NewReader(nil)})
	require.ErrorIs(t, err, errBroken)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	info := streamInfo(44100, 2, 16)
	whole := noise(4, 2, 100, 16).frame(0)

	tests := []struct {
		name   string
		ctx    context.Context //nolint:containedctx // Each case has its own.
		reader io.Reader
		want   error
	}{
		{"nothing", t.Context(), bytes.NewReader(nil), ErrNoStream},
		{"no stream", t.Context(), bytes.NewReader(make([]byte, 100000)), ErrNoStream},
		{"part of a frame alone", t.Context(), bytes.NewReader(whole[:200]), ErrNoStream},
		{"end inside the metadata", t.Context(), bytes.NewReader(info[:20]), io.ErrUnexpectedEOF},
		{"read error in the metadata", t.Context(), io.MultiReader(bytes.NewReader(info[:20]), iotest.ErrReader(errBroken)), errBroken},
		{"read error in the first frame", t.Context(), io.MultiReader(bytes.NewReader(append(info, whole[:20]...)), iotest.ErrReader(errBroken)), errBroken},
		{"canceled", canceled, bytes.NewReader(append(info, whole...)), context.Canceled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			decoder, err := OpenStream(tt.ctx, tt.reader)
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, decoder)
		})
	}
}

// TestReadSizes checks that buffers of any size give the same samples in whole groups.
func TestReadSizes(t *testing.T) {
	t.Parallel()

	first, second := noise(6, 3, 100, 16), noise(7, 3, 33, 16)
	stream := slices.Concat(first.frame(0), second.frame(1))
	want := slices.Concat(first.interleaved(), second.interleaved())

	for _, size := range []int{3, 4, 7, 299, 300, 301, 1000} {
		decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
		require.NoError(t, err)

		buffer := make([]int32, size)
		buffer[size-1] = 1 << 30

		read, err := decoder.Read(buffer)
		require.NoError(t, err)
		assert.Equal(t, min(size/3*3, len(want)), read)

		if read < size {
			assert.Equal(t, int32(1<<30), buffer[size-1], "size %d", size)
		}

		rest, err := readAll(t, decoder, size)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, want, slices.Concat(buffer[:read], rest), "size %d", size)

		read, err = decoder.Read(buffer[:2])
		assert.Zero(t, read)
		assert.Equal(t, io.ErrShortBuffer, err)
	}
}

// TestReadError checks that a read error comes with the samples before it, and that the next Read
// carries on without a gap.
func TestReadError(t *testing.T) {
	t.Parallel()

	first, second := noise(15, 1, 80, 16), noise(16, 1, 80, 16)
	stream := slices.Concat(first.frame(0), second.frame(1))
	middle := len(stream) - 60

	decoder, err := OpenStream(t.Context(), &steps{{nil, stream[:4]}, {nil, stream[4:middle]}, {errBroken, nil}, {io.EOF, stream[middle:]}})
	require.NoError(t, err)

	buffer := make([]int32, 160)

	read, err := decoder.Read(buffer)
	require.ErrorIs(t, err, errBroken)
	assert.Equal(t, first.interleaved(), buffer[:read])

	read, err = decoder.Read(buffer)
	require.NoError(t, err)
	assert.Equal(t, second.interleaved(), buffer[:read])
}

// TestOpenStreamCanceled checks that OpenStream stops when its context ends inside metadata that goes on for ever.
func TestOpenStreamCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	reads := 0

	_, err := OpenStream(ctx, io.MultiReader(bytes.NewReader(streamInfo(44100, 2, 16)[:4]), readerFunc(func(buffer []byte) (int, error) {
		reads++

		if reads == 10 {
			cancel()
		}

		// Each block is one of padding with no bytes.
		return copy(buffer, "\x01\x00\x00\x00"), nil
	})))

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 10, reads)
}

// TestReadAfterOpen checks that the context of Open and OpenStream has no effect on a later Read or Seek.
func TestReadAfterOpen(t *testing.T) {
	t.Parallel()

	head, made := fixedInfo(4096, 0), fixedStream(222, 2, 40, 4096)

	for name, file := range map[string][]byte{"native": append(head, made.from(0)...)} {
		ctx, cancel := context.WithCancel(t.Context())

		decoder, err := Open(ctx, bytes.NewReader(file))
		require.NoError(t, err, name)

		stream, err := OpenStream(ctx, bytes.NewReader(file))
		require.NoError(t, err, name)
		cancel()

		require.ErrorIs(t, decoder.Seek(ctx, 100_000), context.Canceled, name)

		for _, opened := range []*Decoder{decoder, stream} {
			got, end := readAll(t, opened, 1000)
			assert.Equal(t, io.EOF, end, name)
			assert.True(t, slices.Equal(made.samples, got), name)
		}
	}
}

// TestReadAllocations checks that decoding allocates nothing once the first frames have sized the
// buffers.
func TestReadAllocations(t *testing.T) {
	made := noise(17, 2, 4096, 16)
	stream := make([]byte, 0, 80*len(made.frame(0)))

	for number := range uint64(80) {
		stream = append(stream, made.frame(number)...)
	}

	decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	buffer := make([]int32, 2*4096)

	for range 10 {
		_, err = decoder.Read(buffer)
		require.NoError(t, err)
	}

	assert.Zero(t, testing.AllocsPerRun(50, func() { _, err = decoder.Read(buffer) }))
	require.NoError(t, err)
}
