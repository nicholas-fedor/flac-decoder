// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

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

			walker, err := startStream(t.Context(), bytes.NewReader(append(flactest.VariableInfo(96000, 6, 20), tt.after...)))
			require.NoError(t, err)
			assert.Equal(t, Info{SampleRate: 96000, Channels: 6, BitDepth: 20}, walker.Info())

			for range 2 {
				read, err := walker.Read(make([]int32, 12))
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

	walker, err := startStream(t.Context(), bytes.NewReader(append(flactest.VariableInfo(768000, 2, 15), bare...)))
	require.NoError(t, err)
	assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, walker.Info())

	got, err := flactest.ReadAll(walker.Read, 100)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.Interleaved(), got)

	_, err = startStream(t.Context(), bytes.NewReader(bare))
	require.ErrorIs(t, err, ErrNoStream)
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

			for _, walker := range startBoth(t, append(slices.Clone(before), stream...)) {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, walker.Info())

				got, err := flactest.ReadAll(walker.Read, 64)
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

			for _, walker := range startBoth(t, append(slices.Clone(before), whole.From(0)...)) {
				got, err := flactest.ReadAll(walker.Read, 64)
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

			for _, walker := range startBoth(t, stream) {
				assert.Equal(t, start, walker.Index())
				assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: int64(tt.silent)}, walker.Stats)

				got, err := flactest.ReadAll(walker.Read, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, slices.Concat(make([]int32, 2*tt.silent), made.Samples[2*80*tt.gone:]), got)
				assert.Equal(t, int64(200*80), walker.Index())
			}
		})
	}
}

// TestOpenDamagedNeighbor damages the start of the first page of another stream, whose last byte is also the first one of
// every frame header. The streams of the file stay together, so a damaged page of one of them is not taken for audio.
func TestOpenDamagedNeighbor(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(33, 2, 6, 100)
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(100, 0), made.Frames...)
	neighbor, later := flactest.OggPacket(flactest.LaterSerial, flactest.OggFirst, "other\xff"), flactest.Damaged(flactest.OggDecoy(0))

	neighbor[0] ^= 1

	file := slices.Concat(flactest.OggDecoy(flactest.OggFirst), neighbor, pages[0], pages[1], later, slices.Concat(pages[2:]...))

	for _, walker := range startBoth(t, file) {
		got := play(walker)
		assert.Equal(t, made.Samples, got.samples)
		assert.Zero(t, got.stats.Silenced)
	}
}

// TestSearchDamagedPages damages each byte of the last metadata page of an Ogg stream, along with the start of the
// first page of audio. Every sample still plays, also after other bytes and when no other page has audio.
func TestSearchDamagedPages(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(26, 2, 6, 100)
	head := flactest.FixedInfo(100, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})

	for _, segments := range []int{1, 255} {
		pages := flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

		for at := range pages[1] {
			for _, before := range []string{"", "junk"} {
				file := append([]byte(before), slices.Concat(pages...)...)
				last := len(before) + len(pages[0])

				file[last+at] ^= 1
				file[last+len(pages[1])] ^= 1

				for _, walker := range startBoth(t, file) {
					assert.True(t, slices.Equal(made.Samples, play(walker).samples), "byte %d after %q", at, before)
				}
			}
		}
	}
}

// TestStartFailure checks that the start of a file gives its error, whichever read or seek fails first. So does the search
// for the last frame.
func TestStartFailure(t *testing.T) {
	t.Parallel()

	head, made := flactest.FixedInfo(500, 0), flactest.FixedRecording(39, 2, 100, 500)
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
	long := flactest.FixedRecording(41, 2, 5, 20_000)

	for name, data := range map[string][]byte{
		"native": append(slices.Clone(head), made.From(0)...),
		"ogg":    slices.Concat(pages...),
		// It takes the second frame to show what the numbers count.
		"numbers against STREAMINFO": append(flactest.VariableInfo(44100, 2, 16), long.From(0)...),
	} {
		reads, seeks, err := flactest.Failures(data, func(file io.ReadSeeker) error {
			_, err := startFile(t.Context(), file)

			return err
		})
		require.NoError(t, err, name)
		assert.Greater(t, reads, 2, name)
		assert.Greater(t, seeks, 2, name)
	}

	// A stream that comes in small pieces can fail between its metadata and the first frame.
	for left := 1; ; left++ {
		stream := bytes.NewReader(append(slices.Clone(head), made.Frames[0]...))

		_, err := startStream(t.Context(), &flactest.HiccupFile{Reader: stream, Left: left, Size: 7})
		if err == nil {
			assert.Greater(t, left, len(head)/7)

			break
		}

		require.ErrorIs(t, err, flactest.ErrBroken)
	}

	_, err := startStream(t.Context(), bytes.NewReader(head[:20]))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestOggJoined checks a stream that starts anywhere in an Ogg file, with nothing or with other bytes before it. It
// has to decode to what is left of the same stream without Ogg. Only a frame that goes on in the next page is lost
// when the first page has no start.
func TestOggJoined(t *testing.T) {
	t.Parallel()

	const size = 100

	made := flactest.FixedRecording(206, 2, 12, size)
	head := flactest.FixedInfo(size, 0)
	native := append(slices.Clone(head), made.From(0)...)
	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
	places := flactest.OggPlaces(pages)
	whole := slices.Concat(pages...)

	for start := 0; start < places[len(native)-900]; start += 19 {
		left, _ := slices.BinarySearch(places, start)

		for _, before := range []string{"", "junk"} {
			want := startBoth(t, slices.Concat([]byte(before), native[left:]))
			got := startBoth(t, slices.Concat([]byte(before), whole[start:]))

			for at := range want {
				wanted, played := play(want[at]), play(got[at])

				require.Equal(t, wanted.length, played.length, "from byte %d", start)

				lost := (len(wanted.samples) - len(played.samples)) / (2 * size)
				rest := wanted.samples[lost*2*size:]

				for frame := 0; frame < len(rest); frame += 2 * size {
					if !slices.Equal(rest[frame:frame+2*size], played.samples[frame:frame+2*size]) {
						lost++
					}
				}

				assert.LessOrEqual(t, lost, 1, "from byte %d", start)
			}
		}
	}
}
