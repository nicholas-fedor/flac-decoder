// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenWrongSize checks that a stream decodes from its first frame when a metadata block has a wrong
// size, and that STREAMINFO still gives what the frames leave out.
//
// The first four bytes after the first frame read as the header of a last block, which ends the
// metadata without an error. A last block with a wrong size does so too.
func TestOpenWrongSize(t *testing.T) {
	t.Parallel()

	const padding = 50

	made, last := flactest.BareRecording(18, 2, 64), []byte{0x80 | flactest.TypePadding, 0, 0, 0, 0}
	head, frames := made.Frames[0], slices.Concat(made.Frames[0], last, made.Frames[1])

	tests := []struct {
		name string
		size int
		last bool
	}{
		{"past the end of the file", 1 << 16, false},
		{"into the first frame", padding + 1, false},
		{"to the second frame", padding + len(head) + len(last), false},
		{"to what reads as a block", padding + len(head), false},
		{"the last block, into the first header", padding + 3, true},
		{"the last block, into the first frame", padding + 40, true},
		{"the last block, too short", padding - 1, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := flactest.VariableInfo(768000, 2, 15)
			file[len(flactest.Marker)] = flactest.TypeStreamInfo

			block := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, padding), Last: tt.last}.Bytes()
			block[1], block[2], block[3] = byte(tt.size>>16), byte(tt.size>>8), byte(tt.size)

			decoders := openBoth(t, slices.Concat(file, block, frames))
			assert.Equal(t, decoders[1].Stats(), decoders[0].Stats())

			for _, decoder := range decoders {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

				got, err := readAll(t, decoder, 256)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, made.Samples, got)
				assert.Zero(t, decoder.Stats().Silenced)
			}
		})
	}

	_, err := Open(t.Context(), bytes.NewReader(flactest.VariableInfo(44100, 2, 16)[:20]))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestOpenWrongTag checks that a stream decodes from its first frame when an ID3v2 tag has a wrong size, and that
// STREAMINFO still gives what the frames leave out. The size can lead over the marker or the first page of the stream.
func TestOpenWrongTag(t *testing.T) {
	t.Parallel()

	const (
		body       = 100
		headerSize = 10
	)

	made := flactest.BareRecording(20, 20, 80)
	head := flactest.VariableInfo(768000, 2, 15, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 60), Last: true})
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	for name, stream := range map[string][]byte{"native": append(head, made.From(0)...), "ogg": slices.Concat(pages...)} {
		for _, size := range []int{
			0, body - 1, body + 1, body + 4, body + 60, body + 1000, body + len(stream), body + len(pages[0]),
			body + len(head) + len(made.Frames[0]) - len(flactest.Marker),
		} {
			tag := make([]byte, headerSize+body)
			copy(tag, flactest.ID3v2{Body: size, Footer: false}.Bytes()[:headerSize])

			for _, decoder := range openBoth(t, slices.Concat(tag, stream)) {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info(), "%s %d", name, size)

				got, err := readAll(t, decoder, 256)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, made.Samples, got, "%s %d", name, size)
				assert.Equal(t, Stats{Frames: 20, Resyncs: 0, Silenced: 0}, decoder.Stats(), "%s %d", name, size)
			}
		}
	}
}

// TestNoFrames checks that STREAMINFO describes a stream without a whole frame, which has no samples.
func TestNoFrames(t *testing.T) {
	t.Parallel()

	whole := flactest.Noise(4, 2, 100, 16).Frame(0)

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

			decoder, err := OpenStream(t.Context(), bytes.NewReader(append(flactest.VariableInfo(96000, 6, 20), tt.after...)))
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

	made := flactest.Noise(5, 2, 64, 15)
	header := made.Header(0)
	header.SampleRate = 0
	bare := header.Frame(made.Subframes())

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(flactest.VariableInfo(768000, 2, 15), bare...)))
	require.NoError(t, err)
	assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

	got, err := readAll(t, decoder, 100)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.Interleaved(), got)

	_, err = OpenStream(t.Context(), bytes.NewReader(bare))
	require.ErrorIs(t, err, ErrNoStream)
}

// TestOpenFailure checks that Open gives the error of a file, whichever read or seek fails first. A second
// stream in the file takes more of them.
func TestOpenFailure(t *testing.T) {
	t.Parallel()

	head, first, second := flactest.FixedInfo(500, 0), flactest.FixedRecording(35, 2, 100, 500), flactest.FixedRecording(36, 2, 30, 300)

	for name, data := range map[string][]byte{
		"native": slices.Concat(head, first.From(0), second.From(0)),
		"ogg": slices.Concat(append(
			flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(head, first.Frames...),
			flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(head, second.Frames...)...,
		)...),
	} {
		for _, seeks := range []bool{false, true} {
			for whole := 0; ; whole++ {
				file := &flactest.BrittleFile{Reader: bytes.NewReader(data), Reads: math.MaxInt, Seeks: math.MaxInt}
				if seeks {
					file.Seeks = whole
				} else {
					file.Reads = whole
				}

				decoder, err := Open(t.Context(), file)
				if err == nil {
					assert.Greater(t, whole, 10, name)

					break
				}

				require.ErrorIs(t, err, flactest.ErrBroken, name)
				assert.Nil(t, decoder, name)
			}
		}
	}
}

// TestOpenMarker checks that a stream after other bytes still has its STREAMINFO, also when the
// marker comes in parts, and that no marker costs any audio, whatever follows it.
func TestOpenMarker(t *testing.T) {
	t.Parallel()

	made := flactest.Noise(22, 2, 64, 15)
	header := made.Header(0)
	header.SampleRate = 0
	// The header leaves its sample rate and bit depth to STREAMINFO.
	stream := append(flactest.VariableInfo(768000, 2, 15), header.Frame(made.Subframes())...)

	for name, before := range map[string][]byte{
		"zeros":                 make([]byte, 3),
		"most of a marker":      []byte("fLa"),
		"a header by chance":    header.Bytes(),
		"more than one read":    bytes.Repeat([]byte("other "), flactest.ReadSize/4),
		"an ID3v2 tag in junk":  append([]byte("junk"), flactest.ID3v2{Body: 300, Footer: false}.Bytes()...),
		"the start of a header": {0xff, 0xf8},
		"the name of a page":    []byte("OggS"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, decoder := range openBoth(t, append(slices.Clone(before), stream...)) {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, decoder.Info())

				got, err := readAll(t, decoder, 64)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, made.Interleaved(), got)
			}
		})
	}

	whole := flactest.FixedRecording(23, 2, 3, 64)
	page := slices.Concat([]byte("\x7fFLAC"), flactest.VariableInfo(44100, 2, 16), []byte("OggS"))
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

			for _, decoder := range openBoth(t, append(slices.Clone(before), whole.From(0)...)) {
				got, err := readAll(t, decoder, 64)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, whole.Samples, got)
			}
		})
	}
}

// TestFirstFrameMissing checks that a stream whose first frames are gone keeps its place, and that
// one that was joined midway starts at once.
func TestFirstFrameMissing(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(28, 2, 200, 80)

	tests := []struct {
		name     string
		metadata []byte
		gone     int
		silent   int
	}{
		{"one frame", flactest.FixedInfo(80, 0), 1, 80},
		{"as many as silence can fill", flactest.FixedInfo(80, 0), 50, 50 * 80},
		{"joined midway", flactest.FixedInfo(80, 0), 51, 0},
		{"no metadata", nil, 1, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := append(slices.Clone(tt.metadata), made.From(tt.gone)...)
			start := int64(tt.gone*80 - tt.silent)

			for _, decoder := range openBoth(t, stream) {
				assert.Equal(t, start, decoder.Position())
				assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: int64(tt.silent)}, decoder.Stats())

				got, err := readAll(t, decoder, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, slices.Concat(make([]int32, 2*tt.silent), made.Samples[2*80*tt.gone:]), got)
				assert.Equal(t, int64(200*80), decoder.Position())
			}
		})
	}
}

// TestOggOpenCost checks how often Open reads and moves a file. Another link after the first one costs little. Another
// stream of the same link that goes on for longer is read about twice. One that lies between the pages of the FLAC
// stream is mostly passed over, even when its first page is damaged. A frame that ends with its page costs no move.
func TestOggOpenCost(t *testing.T) {
	t.Parallel()

	const pages = 200

	head, made := flactest.FixedInfo(80, 0), flactest.FixedRecording(213, 2, 600, 80)
	audio := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
	full := flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025))
	long := bytes.Repeat(full, pages)

	mixed := [][]byte{flactest.Damaged(flactest.OggDecoy(flactest.OggFirst)), audio[0], flactest.OggDecoy(0)}
	for part := range slices.Chunk(audio[1:], 4) {
		mixed = append(append(mixed, part...), full)
	}

	for name, tt := range map[string]struct {
		file  [][]byte
		reads int
	}{
		"alone":               {audio, 40},
		"before a link":       {append(slices.Clone(audio), flactest.OggDecoy(flactest.OggFirst), long), 80},
		"with a damaged part": {mixed, 150},
		"with a longer part":  {slices.Concat([][]byte{flactest.OggDecoy(flactest.OggFirst)}, audio, [][]byte{long}), 3 * pages},
	} {
		file := &flactest.BrittleFile{Reader: bytes.NewReader(slices.Concat(tt.file...)), Reads: math.MaxInt, Seeks: math.MaxInt}

		decoder, err := Open(t.Context(), file)
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(600*80), length, name)
		assert.Less(t, math.MaxInt-file.Reads, tt.reads, name)
		assert.Less(t, math.MaxInt-file.Seeks, 40, name)
	}
}

// TestOggOpenLoneFrame checks a stream with a single frame that is not its first one. The frames of the stream after
// it do not change what the number of that frame counts, so a seek to the start gives what Read gave after Open.
func TestOggOpenLoneFrame(t *testing.T) {
	t.Parallel()

	head, made := flactest.VariableInfo(44100, 2, 16), flactest.FixedRecording(219, 2, 8, 20)
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames[1])
	next := flactest.OggStream{Segments: 2, Serial: flactest.LaterSerial}.Pages(head, made.Frames[2:]...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(append(pages, next...)...)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(21), length, "the number counts samples")

	want, end := readAll(t, decoder, 100)
	require.NoError(t, decoder.Seek(t.Context(), 0))

	got, again := readAll(t, decoder, 100)
	assert.Equal(t, want, got)
	assert.Equal(t, end, again)
	assert.Len(t, got, 2*(1+7*20))
}

// TestOggOpenFramesAfter checks a native stream that follows an Ogg file without a whole frame. Its first frame is the
// first one of the file, although the last link before it has no FLAC stream. Read gives it after Open.
func TestOggOpenFramesAfter(t *testing.T) {
	t.Parallel()

	head, made := flactest.FixedInfo(20, 0), flactest.FixedRecording(220, 2, 8, 20)
	lost := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, flactest.Damaged(made.Frames[0]))

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(
		slices.Concat(lost...), flactest.OggDecoy(flactest.OggFirst), head, made.From(0),
	)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(8*20), length)

	got, _ := readAll(t, decoder, 100)
	assert.Equal(t, made.Samples, got)
}

// TestOggOpenJoined checks the length of a stream that starts inside a page with a whole frame, when another one
// follows it.
func TestOggOpenJoined(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(217, 2, 200, 80), flactest.FixedRecording(218, 2, 50, 80)
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), first.Frames...)
	next := flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(80, 0), later.Frames...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[3:], next)...)[100:]))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(200*80), length)
}
