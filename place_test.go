// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestVideo checks that a video beside the audio changes neither the length nor where a seek leads, where bytes tell the
// frames of the stream from others.
func TestVideo(t *testing.T) {
	t.Parallel()

	const frames = 100

	made, other := flactest.FixedRecording(301, 2, frames, partBlock), flactest.FixedRecording(302, 2, 200, partBlock).Frames
	lost := [][]byte{make([]byte, len(made.Frames[0]))}

	// burst puts a large page of the video after one page with audio of each stream.
	burst := func(at int) func(stream, page int) int {
		return func(_, page int) int {
			if page == at {
				return 60_000
			}

			return 0
		}
	}

	videos := map[string]func(stream, page int) int{
		"no video":                  func(int, int) int { return 0 },
		"beside all of it":          func(int, int) int { return 3000 },
		"beside the second stream":  func(stream, _ int) int { return 3000 * stream },
		"only before foreign ones":  burst(11),
		"only after the first page": burst(0),
	}

	for name, test := range map[string]struct {
		streams [][][]byte
		total   uint64
		want    int
	}{
		"another stream of that length": {[][][]byte{made.Frames[:60], other[:frames]}, frames, 56},
		"foreign frames":                {[][][]byte{slices.Concat(made.Frames[:48], other[120:128], made.Frames[56:])}, 0, frames},
		"foreign frames after damage": {
			[][][]byte{slices.Concat(made.Frames[:47], lost, other[120:128], made.Frames[56:])}, frames, frames,
		},
	} {
		for beside, video := range videos {
			t.Run(name+", "+beside, func(t *testing.T) {
				t.Parallel()

				file := flactest.OggVideo(flactest.FixedInfo(partBlock, test.total*partBlock), video, test.streams...)

				for number := 0; number < test.want; number += 5 {
					// The foreign frames took the place of these.
					if number >= 47 && number < 56 {
						continue
					}

					// Each seek starts before the decoder has looked at every header.
					decoder, err := Open(t.Context(), bytes.NewReader(file))
					require.NoError(t, err)

					length, _ := decoder.Len()
					require.Equal(t, int64(test.want*partBlock), length)

					requireAt(t, decoder, made, int64(number*partBlock), name)
				}
			})
		}
	}
}

// TestInspectVideo checks that a stretch takes up the bytes of its frames, whatever lies beside them.
func TestInspectVideo(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(305, 2, 100, partBlock).Frames, flactest.FixedRecording(306, 2, 200, partBlock).Frames
	file := flactest.OggVideo(flactest.FixedInfo(partBlock, 0), func(int, int) int { return 3000 }, slices.Concat(made[:50], other[120:127], made[50:]))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	found, err := decoder.inspect(t.Context())
	require.NoError(t, err)
	require.Len(t, found.stretches, 3)

	// No header comes after the last frame of the file to show where it ends, so the last stretch leaves it out.
	for at, frames := range []int64{50, 7, 49} {
		assert.Equal(t, frames*int64(len(made[0])), found.stretches[at].bytes(), "%+v", at)
	}
}

// TestVideoAfterEnd checks the length when the search for a frame after the last one goes far past the end of the stream.
// The pages of the video that it goes over do not count, nor does one inside the last frame.
func TestVideoAfterEnd(t *testing.T) {
	t.Parallel()

	// The last frame holds the start of a verbatim one of 65,535 samples, so the decoder reads on for the rest of that.
	header := []byte{0xff, 0xf8, 0x79, 0x18, 0x00, 0xff, 0xfe}
	start := slices.Concat(header, []byte{flactest.CRC8(header), 0x02, 0})

	rest := slices.Repeat([][]byte{make([]byte, 2000)}, 200)

	for name, test := range map[string]struct {
		// size is the block size. A frame of 800 samples takes up two pages.
		size int
		// before is the number of frames of another stream that is cut off before this one.
		before int
		want   int
	}{
		"four times as many bytes":  {500, 11, 100},
		"fewer than four times":     {800, 30, 30},
		"a little fewer than those": {800, 26, 26},
	} {
		made, other := flactest.FixedRecording(307, 2, 99, test.size).Frames, flactest.FixedRecording(308, 2, test.before, test.size).Frames
		last := flactest.Noise(309, 2, test.size, 16)

		for at := range len(start) / 2 {
			last.Channels[1][400+at] = int64(int16(binary.BigEndian.Uint16(start[2*at:])))
		}

		frames, total := slices.Concat(made[1:], [][]byte{last.Frame(99)}, rest), uint64(100*test.size/partBlock)

		for _, video := range []int{0, 3000, 60_000} {
			decoder, err := Open(t.Context(), bytes.NewReader(flactest.OggVideo(flactest.FixedInfo(partBlock, total*partBlock), func(int, int) int { return video }, other, frames)))
			require.NoError(t, err, name)

			length, _ := decoder.Len()
			assert.Equal(t, int64(test.want*test.size), length, "%s, %d", name, video)
		}
	}
}

// TestVideoErrors checks that Open gives every read error while it finds the end of a stream with a video beside it.
func TestVideoErrors(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(311, 2, 40, 300).Frames, flactest.FixedRecording(312, 2, 12, 300).Frames
	data := flactest.OggVideo(flactest.FixedInfo(partBlock, 40*300), func(int, int) int { return 3000 }, other, made[1:])

	requireReadErrors(t, data)
}

// TestCutVideo checks that what lies after the frames that are told apart is taken to hold as much of the FLAC stream as
// what lies before, however little the last stretch shows of that.
func TestCutVideo(t *testing.T) {
	t.Parallel()

	for name, bytes := range map[string]int64{"one frame": frameBytes, "nothing": 0} {
		found := surveyOf([]int{0, 0}, [2]int64{0, 49}, [2]int64{49, 50})
		last := &found.stretches[1]

		last.end.Offset = last.first.Offset + bytes

		// Half the bytes are those of a video.
		for at := range found.stretches {
			row := &found.stretches[at]

			row.first.Stream, row.end.Stream = row.first.Offset/2, row.end.Offset/2
		}

		found.crowded, found.within.Limit = true, timeline.Place{Offset: 90 * frameBytes, Sample: 90 * partBlock}
		found.cut()

		assert.Equal(t, int64(41*frameBytes/2), last.bytes(), name)
	}
}
