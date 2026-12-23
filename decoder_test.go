// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"os"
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

// TestOpenWrongSize checks that a file decodes from its first frame when a metadata block has a wrong
// size, and that STREAMINFO still gives what the frames leave out.
//
// The first four bytes after the first frame read as the header of a last block, which ends the
// metadata without an error.
func TestOpenWrongSize(t *testing.T) {
	t.Parallel()

	first, second := noise(18, 2, 64, 15), noise(19, 2, 64, 15)
	header := flactest.Header{
		Stored: []byte{63}, Number: 0, BlockSize: flactest.BlockSize8, SampleRate: 0, Channels: flactest.Stereo,
		BitDepth: 0, Variable: false,
	}
	head := header.Frame(first.subframes())
	header.Number = 1
	last := []byte{0x80 | flactest.TypePadding, 0, 0, 0, 0}
	frames := slices.Concat(head, last, header.Frame(second.subframes()))

	const padding = 50

	for name, wrong := range map[string]int{
		"past the end of the file": 1 << 16,
		"into the first frame":     padding + 1,
		"to the second frame":      padding + len(head) + len(last),
		"to what reads as a block": padding + len(head),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := streamInfo(768000, 2, 15)
			file[len(flactest.Marker)] = flactest.TypeStreamInfo

			block := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, padding), Last: false}.Bytes()
			block[1], block[2], block[3] = byte(wrong>>16), byte(wrong>>8), byte(wrong)

			decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(file, block, frames)))
			require.NoError(t, err)
			assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

			got, err := readAll(t, decoder, 256)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, slices.Concat(first.interleaved(), second.interleaved()), got)
		})
	}

	_, err := Open(t.Context(), bytes.NewReader(streamInfo(44100, 2, 16)[:20]))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestOpenWrongTag checks that a file decodes from its first frame when the size of an ID3v2 tag
// leads into the audio.
func TestOpenWrongTag(t *testing.T) {
	t.Parallel()

	first, second := noise(20, 2, 80, 16), noise(21, 2, 80, 16)
	tag := flactest.ID3v2{Body: 100, Footer: false}.Bytes()
	// Each byte of the size holds 7 bits, so this adds 128 bytes to it.
	tag[8]++

	file := slices.Concat(tag, streamInfo(44100, 2, 16), first.frame(0), second.frame(1))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	got, err := readAll(t, decoder, 256)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, slices.Concat(first.interleaved(), second.interleaved()), got)
}

// TestOpenErrors checks what each stream that cannot be opened gives.
func TestOpenErrors(t *testing.T) {
	t.Parallel()

	// Every method of a nil file fails.
	var none *os.File

	_, err := Open(t.Context(), none)
	require.ErrorIs(t, err, os.ErrInvalid)

	// A file that fails right after its metadata.
	_, err = Open(t.Context(), struct {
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

// TestNoFrames checks that STREAMINFO describes a stream without a whole frame, which has no samples.
func TestNoFrames(t *testing.T) {
	t.Parallel()

	whole := noise(4, 2, 100, 16).frame(0)

	tests := []struct {
		name  string
		after []byte
		want  error
	}{
		{"no frame", nil, io.EOF},
		{"part of a frame", whole[:200], io.ErrUnexpectedEOF},
		{"part of a frame header", whole[:5], io.ErrUnexpectedEOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			decoder, err := OpenStream(t.Context(), bytes.NewReader(append(streamInfo(96000, 6, 20), tt.after...)))
			require.NoError(t, err)
			assert.Equal(t, Info{SampleRate: 96000, Channels: 6, BitDepth: 20}, decoder.Info())

			for range 2 {
				read, err := decoder.Read(make([]int32, 12))
				assert.Zero(t, read)
				assert.Equal(t, tt.want, err)
			}
		})
	}
}

// TestFormatFromStreamInfo checks a frame whose header leaves its sample rate and bit depth to
// STREAMINFO, and that the same frame alone is not a stream.
func TestFormatFromStreamInfo(t *testing.T) {
	t.Parallel()

	made := noise(5, 2, 64, 15)
	bare := flactest.Header{
		Stored: []byte{63}, Number: 0, BlockSize: flactest.BlockSize8, SampleRate: 0, Channels: flactest.Stereo,
		BitDepth: 0, Variable: false,
	}.Frame(made.subframes())

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(streamInfo(768000, 2, 15), bare...)))
	require.NoError(t, err)
	assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

	got, err := readAll(t, decoder, 100)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.interleaved(), got)

	_, err = OpenStream(t.Context(), bytes.NewReader(bare))
	require.ErrorIs(t, err, ErrNoStream)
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

// TestFormatChange checks that a stream ends before the first frame of another format.
func TestFormatChange(t *testing.T) {
	t.Parallel()

	first := noise(8, 2, 50, 16)

	for name, other := range map[string][]byte{
		"channels":  noise(9, 1, 50, 16).frame(1),
		"bit depth": noise(9, 2, 50, 24).frame(1),
		"sample rate": flactest.Header{
			Stored: []byte{49, 48}, Number: 1, BlockSize: flactest.BlockSize8, SampleRate: flactest.SampleRateKilohertz,
			Channels: flactest.Stereo, BitDepth: flactest.BitDepth16, Variable: false,
		}.Frame(noise(9, 2, 50, 16).subframes()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := OpenStream(t.Context(), bytes.NewReader(slices.Concat(first.frame(0), other, first.frame(2))))
			require.NoError(t, err)

			got, err := readAll(t, decoder, 64)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, first.interleaved(), got)

			_, err = decoder.Read(make([]int32, 2))
			assert.Equal(t, io.EOF, err)
		})
	}
}

// TestDamage checks that damage costs only the frames it touches.
//
// The stream ends in the byte that starts a header, as an ID3v1 tag without a genre does.
func TestDamage(t *testing.T) {
	t.Parallel()

	made := []audio{noise(10, 2, 80, 16), noise(11, 2, 80, 16), noise(12, 2, 80, 16)}
	damaged := made[1].frame(1)
	damaged[100] ^= 1

	stream := slices.Concat(made[0].frame(0), []byte("\xffjunk"), damaged, made[2].frame(2), []byte("\xffTAG\xff"))

	decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	got, err := readAll(t, decoder, 64)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, slices.Concat(made[0].interleaved(), made[2].interleaved()), got)
}

// TestCutStream checks that a stream that ends inside a frame gives every whole frame, then an error
// that stays, wherever the sync code is whole.
func TestCutStream(t *testing.T) {
	t.Parallel()

	first, second := noise(13, 2, 80, 16), noise(14, 2, 80, 16)
	whole, last := first.frame(0), second.frame(1)

	for kept := syncSize; kept < len(last); kept++ {
		decoder, err := OpenStream(t.Context(), bytes.NewReader(slices.Concat(whole, last[:kept])))
		require.NoError(t, err)

		got, err := readAll(t, decoder, 1000)
		require.Equal(t, io.ErrUnexpectedEOF, err)
		assert.Equal(t, first.interleaved(), got, "%d bytes kept", kept)

		_, err = decoder.Read(make([]int32, 2))
		assert.Equal(t, io.ErrUnexpectedEOF, err)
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
