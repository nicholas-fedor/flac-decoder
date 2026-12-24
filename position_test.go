// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// numbered returns the header of a frame.
func numbered(number int64, blockSize int, variable bool) frame.Header {
	return frame.Header{
		Number: number, SampleRate: 44100, BlockSize: blockSize, Channels: 2, BitDepth: 16, Size: 8,
		Decorrelation: frame.Independent, Variable: variable,
	}
}

// TestPosition follows the numbers of frames in a row and checks what each one says of the samples
// before it.
func TestPosition(t *testing.T) {
	t.Parallel()

	// met is a frame, the samples missing before it and the index after it.
	type met struct {
		number        int64
		blockSize     int
		missing, next int64
	}

	tests := []struct {
		name     string
		variable bool
		smallest int
		largest  int
		start    int64
		frames   []met
	}{
		{"fixed", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {4, 100, 200, 500}, {5, 7, 0, 507}}},
		{"variable", true, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable", false, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable without STREAMINFO", false, 0, 0, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable above 31 bits", false, 16, 100, unknown, []met{{1<<31 - 100, 100, 0, 1 << 31}, {1 << 31, 50, 0, 1<<31 + 50}, {1<<31 + 70, 30, 20, 1<<31 + 100}}},
		{"old variable joined above 31 bits", false, 0, 0, unknown, []met{{1 << 31, 100, 0, 1<<31 + 100}, {1<<31 + 100, 50, 0, 1<<31 + 150}}},
		{"first frame lost", false, 100, 100, 0, []met{{1, 100, 100, 200}, {2, 100, 0, 300}}},
		{"only the last frame", false, 100, 100, 0, []met{{3, 40, 300, 340}}},
		{"joined", false, 0, 0, unknown, []met{{7, 100, 0, 800}, {8, 100, 0, 900}, {10, 100, 100, 1100}}},
		{"wrong STREAMINFO", false, 20, 20, 0, []met{{0, 100, 0, 100}, {2, 100, 100, 300}}},
		{"wrong STREAMINFO when joined", false, 200, 200, unknown, []met{{7, 100, 0, 1500}, {8, 100, 0, 900}}},
		{"frame numbers that STREAMINFO denies", false, 16, 100, 0, []met{{0, 100, 0, 100}, {3, 100, 200, 400}}},
		{"blocks of one sample", false, 1, 1, 0, []met{{0, 1, 0, 1}, {1, 1, 0, 2}, {5, 1, 3, 6}}},
		{"numbers that start again", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {0, 30, 0, 30}, {1, 30, 0, 60}, {3, 30, 30, 120}}},
		{"numbers that start again midway", false, 100, 100, 0, []met{{8, 100, 800, 900}, {9, 100, 0, 1000}, {4, 30, 0, 430}, {5, 30, 0, 180}, {7, 30, 30, 240}}},
		{"last frame twice", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {2, 40, 0, 240}, {2, 40, 0, 240}}},
		{"old variable frame twice", false, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {100, 50, 0, 150}, {150, 30, 0, 180}, {200, 9, 20, 209}}},
		{"gap as long as a block", false, 16, 16, 0, []met{{0, 16, 0, 16}, {16, 16, 0, 32}, {17, 16, 0, 288}, {20, 16, 32, 336}}},
		{"later gap as long as a block", false, 16, 16, 0, []met{{0, 16, 0, 16}, {1, 16, 0, 32}, {17, 16, 240, 288}, {18, 16, 0, 304}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				place position
				info  metadata.StreamInfo
			)

			info.MinBlockSize, info.MaxBlockSize = tt.smallest, tt.largest

			place.moveTo(tt.start)
			place.guess(numbered(tt.frames[0].number, tt.frames[0].blockSize, tt.variable), info)

			for _, want := range tt.frames {
				header := numbered(want.number, want.blockSize, tt.variable)
				if place.restarts(header) {
					place.restart(header)
				}

				missing := place.pass(header)
				assert.Equal(t, want, met{want.number, want.blockSize, missing, place.next})
			}
		})
	}
}

// TestBound checks that a block has only the samples of its own number when the numbers count frames, and all of its
// samples when they count samples.
func TestBound(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		step     int
		size     int
		variable bool
		want     int64
	}{
		"a block as long as the step": {80, 80, false, 480},
		"a longer block":              {80, 160, false, 480},
		"a shorter block":             {80, 20, false, 420},
		"unmarked sample numbers":     {1, 160, false, 165},
		"marked sample numbers":       {80, 160, true, 165},
	} {
		place := position{step: tt.step}

		assert.Equal(t, tt.want, place.bound(numbered(5, tt.size, tt.variable)), name)
	}
}

// TestMaxSilence checks which of the two limits of a silence holds, and which block size counts.
func TestMaxSilence(t *testing.T) {
	t.Parallel()

	noRate := numbered(0, 4096, false)
	noRate.SampleRate = 0

	tests := []struct {
		name         string
		last, header frame.Header
		want         int64
	}{
		{"blocks", numbered(0, 4096, false), numbered(1, 16, false), 50 * 4096},
		{"seconds", numbered(0, 16384, false), numbered(1, 16, false), 5 * 44100},
		{"no sample rate", noRate, noRate, 50 * 4096},
		{"no frame before", numbered(0, 0, false), numbered(1, 16, false), 50 * 16},
	}

	for _, tt := range tests {
		place := position{
			last: tt.last, lost: numbered(0, 0, false), next: 0, step: 1, settled: true, restarted: false, followed: false,
		}
		assert.Equal(t, tt.want, place.maxSilence(tt.header), tt.name)
	}
}

// TestJoinedBelow31Bits checks the positions in an old stream that is joined at a number that could count
// frames, right before one that is too large for that.
func TestJoinedBelow31Bits(t *testing.T) {
	t.Parallel()

	const (
		start  = 1<<31 - 100
		frames = 40
		size   = 500
	)

	file, want := make([]byte, 0, 5*frames*size), make([]int32, 0, 2*frames*size)

	for at := range uint64(frames) {
		part := noise(at, 2, size, 16)
		file = append(file, part.frame(start+at*size)...)
		want = append(want, part.interleaved()...)
	}

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	assert.Equal(t, int64(start), decoder.Position())

	length, _ := decoder.Len()
	assert.Equal(t, int64(start+frames*size), length)

	got := make([]int32, 2)

	for sample := int64(0); sample < frames*size; sample += 333 {
		require.NoError(t, decoder.Seek(t.Context(), start+sample))
		require.Equal(t, start+sample, decoder.Position())

		_, err = decoder.Read(got)
		require.NoError(t, err)
		require.Equal(t, want[2*sample:2*sample+2], got, "sample %d", sample)
	}
}

// TestSeekAfterRepeat checks that a decoder that has passed a repeat of some frames still finds the samples
// before it. Going on from the repeat would give silence for the frames that it leaves out.
func TestSeekAfterRepeat(t *testing.T) {
	t.Parallel()

	const size = 500

	made := fixedStream(49, 2, 20, size)
	file := slices.Concat(slices.Concat(made.frames[:10]...), slices.Concat(made.frames[2:4]...), made.from(10))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// The decoder then stands on the second copy of frame 3.
	_, _, err = decodeGroups(decoder, 12*size)
	require.NoError(t, err)
	require.Equal(t, int64(4*size), decoder.Position())

	require.NoError(t, decoder.Seek(t.Context(), 5*size))

	_, samples, err := decodeGroups(decoder, size)
	require.NoError(t, err)
	assert.Equal(t, made.samples[2*5*size:2*6*size], samples)
	assert.Zero(t, decoder.Stats().Silenced)
}

// TestSeekForeign checks that a read and a seek past foreign frames still come to the right samples. Those frames have
// lower numbers and another block size, which must not change what the numbers of the stream count. They can even start
// at 0 when the length in STREAMINFO shows that the stream goes on.
func TestSeekForeign(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(158, 2, frames, size)

	for _, block := range []int{16, 40, 160} {
		foreign := fixedStream(159, 2, 30, block)

		for total, from := range map[uint64]int{0: 20, frames * size: 0} {
			file := slices.Concat(fixedInfo(size, total), slices.Concat(made.frames[:50]...), foreign.from(from), made.from(60))

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			played := play(t, decoder)
			require.Equal(t, io.EOF, played.end)
			require.Equal(t, int64(frames*size), decoder.Position(), "blocks of %d samples", block)
			require.Equal(t, made.samples[2*60*size:], played.samples[len(played.samples)-2*(frames-60)*size:], "blocks of %d samples", block)

			got := make([]int32, 2)

			for sample := int64(60 * size); sample < frames*size; sample += 397 {
				require.NoError(t, decoder.Seek(t.Context(), 0))
				require.NoError(t, decoder.Seek(t.Context(), sample))
				require.Equal(t, sample, decoder.Position(), "blocks of %d samples", block)

				_, err = decoder.Read(got)
				require.NoError(t, err)
				require.Equal(t, made.samples[2*sample:2*sample+2], got, "blocks of %d samples, sample %d", block, sample)
			}
		}
	}
}

// TestReadRepeatOther checks that damaged frames in a second and a third stream give as many silent samples as in a
// stream that cannot seek. The second one holds a repeat, and the third one lacks its first frame.
func TestReadRepeatOther(t *testing.T) {
	t.Parallel()

	const size = 80

	first := fixedStream(190, 2, 40, size)
	second, third := fixedStream(191, 2, 40, 2*size).frames, fixedStream(192, 2, 40, size/2).frames
	lost := make([]byte, 100)

	for name, start := range map[string][]byte{"marked": fixedInfo(2*size, 0), "unmarked": nil} {
		file := slices.Concat(fixedInfo(size, 0), first.from(0), start,
			slices.Concat(second[:10]...), slices.Concat(second[5:8]...), lost, slices.Concat(second[9:12]...),
			slices.Concat(third[1:8]...), lost, slices.Concat(third[9:]...))

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		require.Equal(t, int64(40*size), length, name)

		stream, err := OpenStream(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		want, got := play(t, stream), play(t, decoder)
		assert.Equal(t, int64(2*size+size/2), got.stats.Silenced, name)
		assert.True(t, slices.Equal(want.samples, got.samples), name)
	}
}

// TestReadMissedStart checks a second Ogg stream that lacks its first page, between two damaged pages with audio. Its
// first frames then seem to be in the first stream, and the length cannot leave them out. The numbers still count
// blocks of its own size.
func TestReadMissedStart(t *testing.T) {
	t.Parallel()

	first, second := fixedStream(196, 2, 4, 80), fixedStream(197, 2, 40, 40)
	second.frames[20] = damaged(second.frames[20])

	pages := slices.Concat(
		flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(fixedInfo(80, 0), first.frames...),
		flactest.OggStream{Segments: 6, Serial: laterSerial}.Pages(fixedInfo(40, 0), second.frames...)[1:],
	)

	// The checksums of both pages do not match then, but their frames are whole.
	pages[1][6]++
	pages[2][6]++

	for _, decoder := range openBoth(t, slices.Concat(pages...)) {
		assert.Equal(t, int64(40), play(t, decoder).stats.Silenced)
	}
}

// TestReadCutRepeat checks that a stream that repeats some of its frames still shows that it was cut before the length
// in STREAMINFO.
func TestReadCutRepeat(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(193, 2, 60, size)
	file := slices.Concat(fixedInfo(size, 100*size), slices.Concat(made.frames[:30]...), made.from(20))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(60*size), length)
	assert.Equal(t, io.ErrUnexpectedEOF, play(t, decoder).end)
}

// TestSeekLenOther checks that a seek to the damaged end of a stream leaves the numbers of the next one to count blocks
// of another size. A damaged frame in it then gives as many silent samples as without the seek.
func TestSeekLenOther(t *testing.T) {
	t.Parallel()

	const frames, size, block = 100, 80, 160

	first, second := fixedStream(165, 2, frames, size), fixedStream(166, 2, frames, block)

	first.frames[frames-1], second.frames[30] = damaged(first.frames[frames-1]), damaged(second.frames[30])

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(fixedInfo(size, 0), first.from(0), second.from(0))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	require.Equal(t, int64(frames*size), length)

	for _, left := range []int64{0, 10, size, 2 * size} {
		require.NoError(t, decoder.Seek(t.Context(), length-left))

		got, err := readAll(t, decoder, 1024)
		require.ErrorIs(t, err, io.EOF)
		assert.Len(t, got, int(2*(left+frames*block)), "%d samples before the end", left)
	}
}

// TestSeekReplay checks that a file plays the same again after a seek, although the frames of its second stream have
// shown what numbers count while they played.
func TestSeekReplay(t *testing.T) {
	t.Parallel()

	marked, unmarked := variableStream(true), variableStream(false)
	single, short := fixedStream(146, 2, 1, 160), fixedStream(147, 2, 20, 16)

	// ogg returns two streams in an Ogg file.
	ogg := func(info []byte, frames [][]byte, others ...[]byte) []byte {
		return slices.Concat(append(
			flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(info, frames...),
			flactest.OggStream{Segments: 20, Serial: laterSerial}.Pages(fixedInfo(16, 0), others...)...,
		)...)
	}

	for name, file := range map[string][]byte{
		"native":                  slices.Concat(fixedInfo(80, 0), slices.Concat(marked.frames[:5]...), fixedInfo(80, 900), slices.Concat(unmarked.frames[1:10]...)),
		"ogg":                     ogg(fixedInfo(80, 0), marked.frames[:3], unmarked.frames[1:10]...),
		"ogg with a single frame": ogg(streamInfo(44100, 2, 16), single.frames, short.frames[1:]...),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length, _ := decoder.Len()
		want := play(t, decoder)
		end := decoder.Position()

		for _, sample := range []int64{0, length / 2, length} {
			require.NoError(t, decoder.Seek(t.Context(), sample))

			got := play(t, decoder)
			assert.Equal(t, want.end, got.end, "%s, after a seek to %d", name, sample)
			assert.True(t, slices.Equal(want.samples[2*sample:], got.samples), "%s, after a seek to %d", name, sample)
			assert.Equal(t, end, decoder.Position(), "%s, after a seek to %d", name, sample)
		}
	}
}

// TestPositionLate checks a stream that lacks frames after each of its first three. The frames after those are the
// first ones that show that the numbers count frames, although STREAMINFO says otherwise.
func TestPositionLate(t *testing.T) {
	t.Parallel()

	stream := streamInfo(44100, 2, 16)
	for _, number := range []uint64{0, 40, 80, 81, 82} {
		stream = append(stream, noise(223, 2, 16, 16).frame(number)...)
	}

	decoder, err := Open(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(83*16), length)
}
