// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"math"
	"slices"
	"strings"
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

	first, second := flactest.Noise(1, 2, 300, 16), flactest.Noise(2, 2, 200, 16)
	frames := slices.Concat(first.Frame(0), second.Frame(1))
	samples := slices.Concat(first.Interleaved(), second.Interleaved())
	info := flactest.VariableInfo(48000, 1, 24)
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

				got, err := flactest.ReadAll(decoder.Read, 256)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, samples, got)
			}
		})
	}
}

// TestOpen checks that a file decodes from its start, wherever the file stands.
func TestOpen(t *testing.T) {
	t.Parallel()

	made := flactest.Noise(3, 1, 100, 24)
	file := bytes.NewReader(slices.Concat(flactest.VariableInfo(44100, 1, 24), made.Frame(0)))

	_, err := file.Seek(50, io.SeekStart)
	require.NoError(t, err)

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)

	got, err := flactest.ReadAll(decoder.Read, 64)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.Interleaved(), got)
}

// TestOpenErrors checks what each stream that cannot be opened gives.
func TestOpenErrors(t *testing.T) {
	t.Parallel()

	// A file that fails right after its metadata.
	_, err := Open(t.Context(), struct {
		io.Reader
		io.Seeker
	}{io.MultiReader(bytes.NewReader(flactest.VariableInfo(44100, 2, 16)), iotest.ErrReader(flactest.ErrBroken)), bytes.NewReader(nil)})
	require.ErrorIs(t, err, flactest.ErrBroken)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	info := flactest.VariableInfo(44100, 2, 16)
	whole := flactest.Noise(4, 2, 100, 16).Frame(0)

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
		{"read error in the metadata", t.Context(), io.MultiReader(bytes.NewReader(info[:20]), iotest.ErrReader(flactest.ErrBroken)), flactest.ErrBroken},
		{"read error in the first frame", t.Context(), io.MultiReader(bytes.NewReader(append(info, whole[:20]...)), iotest.ErrReader(flactest.ErrBroken)), flactest.ErrBroken},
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

	first, second := flactest.Noise(6, 3, 100, 16), flactest.Noise(7, 3, 33, 16)
	stream := slices.Concat(first.Frame(0), second.Frame(1))
	want := slices.Concat(first.Interleaved(), second.Interleaved())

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

		rest, err := flactest.ReadAll(decoder.Read, size)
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

	first, second := flactest.Noise(15, 1, 80, 16), flactest.Noise(16, 1, 80, 16)
	stream := slices.Concat(first.Frame(0), second.Frame(1))
	middle := len(stream) - 60

	decoder, err := OpenStream(t.Context(), &flactest.Steps{
		{Err: nil, Data: stream[:4]},
		{Err: nil, Data: stream[4:middle]},
		{Err: flactest.ErrBroken, Data: nil},
		{Err: io.EOF, Data: stream[middle:]},
	})
	require.NoError(t, err)

	buffer := make([]int32, 160)

	read, err := decoder.Read(buffer)
	require.ErrorIs(t, err, flactest.ErrBroken)
	assert.Equal(t, first.Interleaved(), buffer[:read])

	read, err = decoder.Read(buffer)
	require.NoError(t, err)
	assert.Equal(t, second.Interleaved(), buffer[:read])
}

// TestOpenHiccup checks that Open reports a read error although the next read works, wherever it comes in a native
// file and in one in Ogg.
func TestOpenHiccup(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(211, 2, 4, 100)
	head := flactest.FixedInfo(100, 0)

	for name, data := range map[string][]byte{
		"native": append(slices.Clone(head), made.From(0)...),
		"ogg":    slices.Concat(flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// A read ends right before the first frame of the native file, or inside its header. One of 3 bytes also
			// ends inside the start of a page.
			for _, size := range []int{3, len(head), len(head) + 5} {
				for left := 1; ; left++ {
					file := &flactest.HiccupFile{Reader: bytes.NewReader(data), Left: left, Size: size}

					_, err := Open(t.Context(), file)
					if file.Left > 0 {
						require.NoError(t, err)

						break
					}

					require.ErrorIs(t, err, flactest.ErrBroken, "read %d", left)
					assert.Zero(t, file.Left, "no read comes after it")
				}
			}
		})
	}
}

// TestOpenStreamCanceled checks that OpenStream stops when its context ends inside metadata that goes on for ever.
func TestOpenStreamCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	reads := 0

	_, err := OpenStream(ctx, io.MultiReader(bytes.NewReader(flactest.VariableInfo(44100, 2, 16)[:4]), flactest.ReaderFunc(func(buffer []byte) (int, error) {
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

	head, made := flactest.FixedInfo(4096, 0), flactest.FixedRecording(222, 2, 40, 4096)
	pages := flactest.OggStream{Segments: 100, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	for name, file := range map[string][]byte{"native": append(head, made.From(0)...), "ogg": slices.Concat(pages...)} {
		ctx, cancel := context.WithCancel(t.Context())

		decoder, err := Open(ctx, bytes.NewReader(file))
		require.NoError(t, err, name)

		stream, err := OpenStream(ctx, bytes.NewReader(file))
		require.NoError(t, err, name)
		cancel()

		require.ErrorIs(t, decoder.Seek(ctx, 100_000), context.Canceled, name)

		for _, opened := range []*Decoder{decoder, stream} {
			got, end := flactest.ReadAll(opened.Read, 1000)
			assert.Equal(t, io.EOF, end, name)
			assert.True(t, slices.Equal(made.Samples, got), name)
		}
	}
}

// TestOggCanceled checks that Open and OpenStream stop when their context ends, although only pages of another stream
// follow. That is so without a FLAC stream, inside the metadata, inside a frame and after the last one.
func TestOggCanceled(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: []byte{0}})
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, flactest.FixedRecording(221, 2, 4, 80).Frames...)
	whole := slices.Concat(pages...)
	video := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025)), 100)

	for name, start := range map[string][]byte{
		"no FLAC stream": nil, "metadata": pages[0], "frame": whole[:len(whole)-20], "end": whole,
	} {
		for _, seeks := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			file := bytes.NewReader(slices.Concat(flactest.OggDecoy(flactest.OggFirst), start, video))
			reads := 0

			read := flactest.ReaderFunc(func(buffer []byte) (int, error) {
				reads++

				if reads == 10 {
					cancel()
				}

				return file.Read(buffer)
			})

			var err error
			if seeks {
				_, err = Open(ctx, struct {
					io.Reader
					io.Seeker
				}{read, file})
			} else {
				_, err = OpenStream(ctx, read)
			}

			cancel()

			// OpenStream needs no more than the first frame.
			if !seeks && (name == "frame" || name == "end") {
				require.NoError(t, err, name)
			} else {
				require.ErrorIs(t, err, context.Canceled, name)
			}

			assert.LessOrEqual(t, reads, 10, name)
		}
	}
}

// TestSeekKeepsResync checks that a seek that fails between two frames does not hide that bytes were passed over to
// find the second one.
func TestSeekKeepsResync(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(210, 2, 2, 100)
	// The first read ends where the second frame starts.
	junk := make([]byte, flactest.ReadSize-len(made.Frames[0]))
	file := &flactest.BrittleFile{
		Reader: bytes.NewReader(slices.Concat(made.Frames[0], junk, made.Frames[1])), Reads: math.MaxInt, Seeks: math.MaxInt,
	}

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)

	group := make([]int32, 2*100)

	_, err = decoder.Read(group)
	require.NoError(t, err)

	file.Reads = 0

	_, err = decoder.Read(group)
	require.ErrorIs(t, err, flactest.ErrBroken)
	require.ErrorIs(t, decoder.Seek(t.Context(), 50), flactest.ErrBroken)

	file.Reads = math.MaxInt

	_, err = decoder.Read(group)
	require.NoError(t, err)
	assert.Equal(t, made.Samples[2*100:], group)
	assert.Equal(t, 1, int(decoder.Stats().Resyncs))
}

// TestReadAllocations checks that decoding allocates nothing once the first frames have sized the
// buffers, in a native stream and in one in Ogg.
func TestReadAllocations(t *testing.T) {
	made := flactest.Noise(17, 2, 4096, 16)
	frames := make([][]byte, 80)

	for number := range frames {
		frames[number] = made.Frame(uint64(number))
	}

	pages := flactest.OggStream{Segments: 100, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(4096, 0), frames...)

	for name, stream := range map[string][]byte{"native": slices.Concat(frames...), "ogg": slices.Concat(pages...)} {
		decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
		require.NoError(t, err)

		buffer := make([]int32, 2*4096)

		for range 20 {
			_, err = decoder.Read(buffer)
			require.NoError(t, err)
		}

		assert.Zero(t, testing.AllocsPerRun(50, func() { _, err = decoder.Read(buffer) }), name)
		require.NoError(t, err)
	}
}

// TestZeroDecoder checks that a decoder that has opened nothing has no known length and refuses a seek.
func TestZeroDecoder(t *testing.T) {
	t.Parallel()

	var decoder Decoder

	length, known := decoder.Len()
	assert.Zero(t, length)
	assert.False(t, known)
	require.Equal(t, ErrNotSeekable, decoder.Seek(t.Context(), 0))
}
