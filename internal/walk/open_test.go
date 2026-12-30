// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"fmt"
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

	// after is what follows the metadata, and want is how the stream ends.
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

	// before is what comes before the stream.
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

	// before holds a marker that starts no stream.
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

// TestStartMidway checks that a stream that is joined midway starts at its first whole frame, without silence before it.
// It can be joined right before a frame or inside one, and the metadata before it can be larger than all of the audio.
func TestStartMidway(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(28, 2, 200, 80)
	cover := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 200_000), Last: true}
	table := flactest.SeekTable(flactest.SeekPoint{Sample: 9 * 80, Offset: 0, BlockSize: 80})

	// Each case has the metadata of a stream.
	for name, metadata := range map[string][]byte{
		"STREAMINFO":                    flactest.FixedInfo(80, 0),
		"a length":                      flactest.FixedInfo(80, 200*80),
		"a cover":                       flactest.FixedInfo(80, 0, cover),
		"a seek table that starts late": flactest.FixedInfo(80, 0, table, cover),
		"no metadata":                   nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// The rest of the frame before is damaged audio. Close to the start, it can also be the first frame itself.
			for _, join := range []struct{ first, rest int }{
				{1, 0}, {9, 0}, {9, 40}, {50, 0}, {50, 40}, {51, 0}, {51, 40}, {150, 0}, {150, 40},
			} {
				before, frames := made.Frames[join.first-1], slices.Clone(made.Frames[join.first:])
				frames[0] = slices.Concat(before[len(before)-join.rest:], frames[0])

				// Each case has the same stream in another container.
				files := map[string][]byte{"native": slices.Concat(metadata, slices.Concat(frames...))}
				if metadata != nil {
					// Small pages have many headers, which are no part of the stream.
					ogg := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}
					files["ogg"] = slices.Concat(ogg.Pages(metadata, frames...)...)
				}

				for kind, file := range files {
					t.Run(fmt.Sprintf("%s, frame %d, %d bytes before it", kind, join.first, join.rest), func(t *testing.T) {
						t.Parallel()

						for _, walker := range startBoth(t, file) {
							assert.Equal(t, int64(join.first*80), walker.Index())

							got := play(walker)
							assert.True(t, slices.Equal(made.Samples[2*80*join.first:], got.samples))
							assert.Zero(t, got.stats.Silenced)
							assert.Equal(t, int64(200*80), walker.Index())
						}
					})
				}
			}
		})
	}
}

// TestStartDamaged checks that damaged frames at the start give silence for all of their samples, also when it takes
// longer than the limits for frames that are missing without a trace. A seek into the silence gives what is left of it.
func TestStartDamaged(t *testing.T) {
	t.Parallel()

	cover := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 200_000), Last: true}
	table := flactest.SeekTable(flactest.SeekPoint{Sample: 100 * 80, Offset: 0, BlockSize: 80})

	// Each case has the first frame of the stream and the first whole one. The damaged ones can be quiet, or have damaged
	// headers.
	tests := []struct {
		name          string
		metadata      []byte
		start, whole  int
		quiet, header bool
	}{
		{"one frame", flactest.FixedInfo(80, 0), 0, 1, false, false},
		{"one header", flactest.FixedInfo(80, 0), 0, 1, false, true},
		{"many frames", flactest.FixedInfo(80, 200*80), 0, 120, false, false},
		{"many headers", flactest.FixedInfo(80, 0, cover), 0, 120, false, true},
		{"quiet frames before loud ones", flactest.FixedInfo(80, 0), 0, 120, true, false},
		{"after a splice", flactest.FixedInfo(80, 0, table, cover), 100, 103, false, false},
		{"headers after a splice", flactest.FixedInfo(80, 0, table, cover), 100, 103, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			made := flactest.FixedRecording(29, 2, 200, 80)

			for at := tt.start; at < tt.whole; at++ {
				if tt.quiet {
					made.Frames[at] = flactest.Silence(2, 80).ConstantFrame(uint64(at))
				}

				made.Frames[at] = flactest.Damaged(made.Frames[at])

				if tt.header {
					made.Frames[at][0] ^= 1
				}
			}

			clear(made.Samples[2*80*tt.start : 2*80*tt.whole])

			ogg := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(tt.metadata, made.Frames[tt.start:]...)

			for _, file := range [][]byte{append(slices.Clone(tt.metadata), made.From(tt.start)...), slices.Concat(ogg...)} {
				walkers := startBoth(t, file)

				for _, walker := range walkers {
					assert.Equal(t, int64(tt.start*80), walker.Index())

					got := play(walker)
					assert.True(t, slices.Equal(made.Samples[2*80*tt.start:], got.samples))
					assert.Equal(t, int64((tt.whole-tt.start)*80), got.stats.Silenced)
				}

				for _, sample := range []int{tt.start * 80, tt.whole*80 - 1, tt.whole * 80} {
					require.NoError(t, seek(t.Context(), walkers[1], int64(sample)))
					assert.True(t, slices.Equal(made.Samples[2*sample:], play(walkers[1]).samples), "sample %d", sample)
				}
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

	// Each case has a whole file.
	for name, data := range map[string][]byte{
		"native": append(slices.Clone(head), made.From(0)...),
		"ogg":    slices.Concat(pages...),
		// It takes the second frame to show what the numbers count.
		"numbers against STREAMINFO": append(flactest.VariableInfo(44100, 2, 16), long.From(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			reads, seeks, err := flactest.Failures(data, func(file io.ReadSeeker) error {
				_, err := startFile(t.Context(), file)

				return err
			})
			require.NoError(t, err)
			assert.Greater(t, reads, 2)
			assert.Greater(t, seeks, 2)
		})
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
