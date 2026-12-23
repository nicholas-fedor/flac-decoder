// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenWrongSize checks that a file decodes from its first frame when a metadata block has a wrong
// size, and that STREAMINFO still gives what the frames leave out.
//
// The first four bytes after the first frame read as the header of a last block, which ends the
// metadata without an error.
func TestOpenWrongSize(t *testing.T) {
	t.Parallel()

	first, second := noise(18, 2, 64, 15), noise(19, 2, 64, 15)
	header := first.header(0)
	header.SampleRate = 0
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
	header := made.header(0)
	header.SampleRate = 0
	bare := header.Frame(made.subframes())

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(streamInfo(768000, 2, 15), bare...)))
	require.NoError(t, err)
	assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

	got, err := readAll(t, decoder, 100)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.interleaved(), got)

	_, err = OpenStream(t.Context(), bytes.NewReader(bare))
	require.ErrorIs(t, err, ErrNoStream)
}

// TestOpenFailure checks that Open gives the error of a file, whichever read or seek fails first.
func TestOpenFailure(t *testing.T) {
	t.Parallel()

	data := append(fixedInfo(500, 0), fixedStream(35, 2, 100, 500).from(0)...)

	for _, seeks := range []bool{false, true} {
		for whole := 0; ; whole++ {
			file := &brittleFile{Reader: bytes.NewReader(data), reads: math.MaxInt, seeks: math.MaxInt}
			if seeks {
				file.seeks = whole
			} else {
				file.reads = whole
			}

			decoder, err := Open(t.Context(), file)
			if err == nil {
				assert.Greater(t, whole, 2)

				break
			}

			require.ErrorIs(t, err, errBroken)
			assert.Nil(t, decoder)
		}
	}
}

// TestOpenMarker checks that a stream after other bytes still has its STREAMINFO, also when the
// marker comes in parts, and that no marker costs any audio, whatever follows it.
func TestOpenMarker(t *testing.T) {
	t.Parallel()

	made := noise(22, 2, 64, 15)
	header := made.header(0)
	header.SampleRate = 0
	// The header leaves its sample rate and bit depth to STREAMINFO.
	stream := append(streamInfo(768000, 2, 15), header.Frame(made.subframes())...)

	for name, before := range map[string][]byte{
		"zeros":                 make([]byte, 3),
		"most of a marker":      []byte("fLa"),
		"a header by chance":    header.Bytes(),
		"more than one read":    bytes.Repeat([]byte("other "), readSize/4),
		"an ID3v2 tag in junk":  append([]byte("junk"), flactest.ID3v2{Body: 300, Footer: false}.Bytes()...),
		"the start of a header": {0xff, 0xf8},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, decoder := range openBoth(t, append(slices.Clone(before), stream...)) {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

				got, err := readAll(t, decoder, 64)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, made.interleaved(), got)
			}
		})
	}

	whole := fixedStream(23, 2, 3, 64)
	page := slices.Concat([]byte("\x7fFLAC"), streamInfo(44100, 2, 16), []byte("OggS"))
	// The block after STREAMINFO is the last one in a stream of its own.
	page[5+len(flactest.Marker)] = flactest.TypeStreamInfo

	// An entry for audio of 2 channels and 16 bits, after the four bytes that name its kind.
	box := [22]byte{7: 1, 17: 2, 19: 16}

	for name, before := range map[string][]byte{
		"a forbidden block":     []byte("junk" + flactest.Marker + "\x7f"),
		"a box of an MP4 file":  slices.Concat([]byte("junk"+flactest.Marker), box[:]),
		"a page of an Ogg file": page,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, decoder := range openBoth(t, append(slices.Clone(before), whole.from(0)...)) {
				got, err := readAll(t, decoder, 64)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, whole.samples, got)
			}
		})
	}
}

// TestLen checks that the frames give the length, whatever STREAMINFO says and whatever follows them.
func TestLen(t *testing.T) {
	t.Parallel()

	made := fixedStream(24, 2, 50, 80)
	audio := made.from(0)

	for name, file := range map[string][]byte{
		"right total":     append(fixedInfo(80, 50*80), audio...),
		"no total":        append(fixedInfo(80, 0), audio...),
		"total too small": append(fixedInfo(80, 100), audio...),
		"no metadata":     audio,
		"tag at the end":  slices.Concat(fixedInfo(80, 50*80), audio, make([]byte, 3*minLead)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, known := decoder.Len()
			assert.True(t, known)
			assert.Equal(t, int64(50*80), length)
			assert.Zero(t, decoder.Position())
			assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: 0}, decoder.Stats())

			got, err := readAll(t, decoder, 1000)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, made.samples, got)
			assert.Equal(t, length, decoder.Position())
		})
	}

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(fixedInfo(80, 50*80), audio...)))
	require.NoError(t, err)

	length, known := decoder.Len()
	assert.False(t, known)
	assert.Zero(t, length)
}

// TestLenFormatChange checks that the length ends where the format changes, however much audio of
// other formats follows.
func TestLenFormatChange(t *testing.T) {
	t.Parallel()

	first, second, third := fixedStream(25, 2, 400, 80), fixedStream(26, 1, 700, 80), fixedStream(27, 3, 300, 80)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(first.from(0), second.from(0), third.from(0))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(400*80), length)

	got, err := readAll(t, decoder, 1000)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, first.samples, got)
}

// TestFirstFrameMissing checks that a stream whose first frames are gone keeps its place, and that
// one that was joined midway starts at once.
func TestFirstFrameMissing(t *testing.T) {
	t.Parallel()

	made := fixedStream(28, 2, 200, 80)

	tests := []struct {
		name     string
		metadata []byte
		gone     int
		silent   int
	}{
		{"one frame", fixedInfo(80, 0), 1, 80},
		{"as many as silence can fill", fixedInfo(80, 0), 50, 50 * 80},
		{"joined midway", fixedInfo(80, 0), 51, 0},
		{"no metadata", nil, 1, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := append(slices.Clone(tt.metadata), made.from(tt.gone)...)
			start := int64(tt.gone*80 - tt.silent)

			for _, decoder := range openBoth(t, stream) {
				assert.Equal(t, start, decoder.Position())
				assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: int64(tt.silent)}, decoder.Stats())

				got, err := readAll(t, decoder, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, slices.Concat(make([]int32, 2*tt.silent), made.samples[2*80*tt.gone:]), got)
				assert.Equal(t, int64(200*80), decoder.Position())
			}
		})
	}
}
