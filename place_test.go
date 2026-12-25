// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// film returns an Ogg file with the pages of a video beside FLAC streams.
//
// Parameters:
//   - video: returns the number of bytes in the page of the video after a page with audio. It takes the index of the
//     stream and that of the page. No page comes there when it returns 0.
//   - total: the length in the STREAMINFO of every stream, in frames.
//   - streams: the frames of the streams, which follow each other and have the same number. All but the last one are cut
//     off, so they lack their last page with up to four frames.
//
// Returns:
//   - []byte: the file.
func film(video func(stream, page int) int, total uint64, streams ...[][]byte) []byte {
	var file []byte

	for stream, frames := range streams {
		pages := flactest.OggStream{Segments: 8, Serial: flacSerial}.Pages(fixedInfo(partBlock, total*partBlock), frames...)

		if stream < len(streams)-1 {
			pages = pages[:len(pages)-1]
		}

		file = slices.Concat(file, otherPage(flactest.OggFirst), pages[0])

		for page, audio := range pages[1:] {
			file = append(file, audio...)

			if size := video(stream, page); size > 0 {
				file = append(file, flactest.OggPacket(otherSerial, 0, string(make([]byte, size)))...)
			}
		}
	}

	return file
}

// TestVideo checks that a video beside the audio changes neither the length nor where a seek leads, where bytes tell the
// frames of the stream from others.
func TestVideo(t *testing.T) {
	t.Parallel()

	const frames = 100

	made, other := fixedStream(301, 2, frames, partBlock), fixedStream(302, 2, 200, partBlock).frames
	lost := [][]byte{make([]byte, len(made.frames[0]))}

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
		"another stream of that length": {[][][]byte{made.frames[:60], other[:frames]}, frames, 56},
		"foreign frames":                {[][][]byte{slices.Concat(made.frames[:48], other[120:128], made.frames[56:])}, 0, frames},
		"foreign frames after damage": {
			[][][]byte{slices.Concat(made.frames[:47], lost, other[120:128], made.frames[56:])}, frames, frames,
		},
	} {
		for beside, video := range videos {
			t.Run(name+", "+beside, func(t *testing.T) {
				t.Parallel()

				file := film(video, test.total, test.streams...)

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

// TestPlaceSince checks that the bytes between two places are those of the FLAC stream alone, and that they are the same
// after the decoder has been elsewhere.
func TestPlaceSince(t *testing.T) {
	t.Parallel()

	// Most of these frames go on in a second page, after one of the video.
	made := fixedStream(303, 2, 40, 300)
	file := film(func(int, int) int { return 3000 }, 0, made.frames)

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	first := decoder.here()

	require.NoError(t, decoder.nextFrame(t.Context(), unknown))

	second := decoder.here()

	for number := 2; number < 40; number++ {
		require.NoError(t, decoder.nextFrame(t.Context(), unknown))

		size := int64(len(slices.Concat(made.frames[:number]...)))
		assert.Equal(t, size, decoder.here().since(first), "%+v", number)
		assert.Equal(t, size+int64(len(made.frames[number])), decoder.past().since(first), "%+v", number)
	}

	decoder.moveTo(second)

	require.NoError(t, decoder.nextFrame(t.Context(), unknown))
	assert.Equal(t, second, decoder.here())
	assert.False(t, decoder.resynced)
	assert.Equal(t, int64(len(made.frames[0])+len(made.frames[1])), decoder.past().since(first))
}

// TestVideoGap checks that the bytes of a video count neither for the frames that are missing between two others nor for
// the size of a frame.
func TestVideoGap(t *testing.T) {
	t.Parallel()

	// Each frame takes up five segments, so most of them go on in a second page.
	made := fixedStream(304, 2, 60, 300).frames
	lost := slices.Repeat([][]byte{make([]byte, len(made[0]))}, 4)

	for name, test := range map[string]struct {
		audio  [][]byte
		broken bool
	}{
		"damaged frames":              {slices.Concat(made[:8], lost, made[12:20]), false},
		"damaged frames, then a jump": {slices.Concat(made[:8], lost, made[24:32]), true},
	} {
		for _, size := range []int{1, 3000, 60_000} {
			decoder, err := OpenStream(t.Context(), bytes.NewReader(film(func(int, int) int { return size }, 0, test.audio)))
			require.NoError(t, err)

			for range 15 {
				require.NoError(t, decoder.nextFrame(t.Context(), unknown))
			}

			assert.Equal(t, test.broken, decoder.position.broken, "%s, %d", name, size)
		}
	}
}

// TestInspectVideo checks that a stretch takes up the bytes of its frames, whatever lies beside them.
func TestInspectVideo(t *testing.T) {
	t.Parallel()

	made, other := fixedStream(305, 2, 100, partBlock).frames, fixedStream(306, 2, 200, partBlock).frames
	file := film(func(int, int) int { return 3000 }, 0, slices.Concat(made[:50], other[120:127], made[50:]))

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
		made, other := fixedStream(307, 2, 99, test.size).frames, fixedStream(308, 2, test.before, test.size).frames
		last := noise(309, 2, test.size, 16)

		for at := range len(start) / 2 {
			last.channels[1][400+at] = int64(int16(binary.BigEndian.Uint16(start[2*at:])))
		}

		frames, total := slices.Concat(made[1:], [][]byte{last.frame(99)}, rest), uint64(100*test.size/partBlock)

		for _, video := range []int{0, 3000, 60_000} {
			decoder, err := Open(t.Context(), bytes.NewReader(film(func(int, int) int { return video }, total, other, frames)))
			require.NoError(t, err, name)

			length, _ := decoder.Len()
			assert.Equal(t, int64(test.want*test.size), length, "%s, %d", name, video)
		}
	}
}

// TestVideoErrors checks that Open gives every read error while it finds the end of a stream with a video beside it.
func TestVideoErrors(t *testing.T) {
	t.Parallel()

	made, other := fixedStream(311, 2, 40, 300).frames, fixedStream(312, 2, 12, 300).frames
	data := film(func(int, int) int { return 3000 }, 40*300/partBlock, other, made[1:])

	for left := 1; ; left++ {
		file := &hiccupFile{Reader: bytes.NewReader(data), left: left, size: readSize}

		_, err := Open(t.Context(), file)
		if file.left > 0 {
			require.NoError(t, err)

			return
		}

		require.ErrorIs(t, err, errBroken, "read %d", left)
	}
}

// TestSourceStreamAt checks that an offset in the file gives the one in the FLAC stream, wherever the source is.
func TestSourceStreamAt(t *testing.T) {
	t.Parallel()

	made := fixedStream(310, 2, 40, 300)
	file := film(func(int, int) int { return 3000 }, 0, made.frames)

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	first := decoder.here()

	for number := range 40 {
		if number > 0 {
			require.NoError(t, decoder.nextFrame(t.Context(), unknown))
		}

		end := decoder.past()

		got, failure := decoder.source.streamAt(end.offset, first)
		require.NoError(t, failure)
		assert.Equal(t, end.stream, got, "%+v", number)

		decoder.moveTo(end)
	}

	// The stream ends before that offset.
	end := decoder.past().stream

	got, err := decoder.source.streamAt(int64(len(file))+1, first)
	require.NoError(t, err)
	assert.Equal(t, end, got)

	// Each offset goes back to the first frame, so the source reads there again.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	decoder.source.input = input{reader: bytes.NewReader(file), ctx: ctx}

	_, err = decoder.source.streamAt(int64(len(file)), first)
	require.ErrorIs(t, err, errRead)
}

// TestCutVideo checks that what lies after the frames that are told apart is taken to hold as much of the FLAC stream as
// what lies before, however little the last stretch shows of that.
func TestCutVideo(t *testing.T) {
	t.Parallel()

	for name, bytes := range map[string]int64{"one frame": frameBytes, "nothing": 0} {
		found := surveyOf([]int{0, 0}, [2]int64{0, 49}, [2]int64{49, 50})
		last := &found.stretches[1]

		last.end.offset = last.first.offset + bytes

		// Half the bytes are those of a video.
		for at := range found.stretches {
			row := &found.stretches[at]

			row.first.stream, row.end.stream = row.first.offset/2, row.end.offset/2
		}

		found.crowded = true
		found.cut(place{offset: 90 * frameBytes, sample: 90 * partBlock})
		assert.Equal(t, int64(41*frameBytes/2), last.bytes(), name)
	}
}

// TestPlaceEstimate checks that an estimate stays between the two places.
func TestPlaceEstimate(t *testing.T) {
	t.Parallel()

	low, high := place{offset: 1000, sample: 100}, place{offset: 3000, sample: 200}

	for sample, want := range map[int64]int64{0: 1000, 100: 1000, 150: 2000, 175: 2500, 200: 3000, 900: 3000} {
		assert.Equal(t, want, low.estimate(high, sample), "%+v", sample)
	}
}
