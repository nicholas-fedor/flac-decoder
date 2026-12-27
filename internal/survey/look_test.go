// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestLenManyStreams checks a file of many short streams, in which a repeated look at a few frames finds them one by
// one. Zeros after each frame give the streams a size at which each look finds a later start than the first one.
func TestLenManyStreams(t *testing.T) {
	t.Parallel()

	const size = 80

	quiet := flactest.Silence(1, size)
	file, room := flactest.FixedInfo(size, 0), 39200

	for _, frames := range []int{11, 22, 42, 79, 150, 284, 536, 1013, 1913, 2500, 2500, 2500, 2500, 2500, 2500} {
		for number := range uint64(frames) {
			made := quiet.ConstantFrame(number)
			file = append(append(file, made...), make([]byte, max(0, room/frames-len(made)))...)
		}

		room = 11445
	}

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	assert.Equal(t, int64(11*size), walker.Position.Limit.Sample)
}

// TestLenFewStreams checks that Measure reads only parts of a file in which three streams follow each other, with markers
// between them and without. All of them start with the same silence.
func TestLenFewStreams(t *testing.T) {
	t.Parallel()

	const frames, size, readSize = 2000, 80, 1000

	made := make([][]byte, 0, 3)
	for seed := range uint64(3) {
		made = append(made, quietStream(198+seed, 2, frames, size).From(0))
	}

	for name, start := range map[string][]byte{"marked": flactest.FixedInfo(size, 1), "unmarked": nil} {
		file := slices.Concat(flactest.FixedInfo(size, 0), made[0], start, made[1], start, made[2])

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample, name)
		assert.Less(t, readsOf(t, file, readSize), len(file)/readSize/4, name)
	}
}

// jumped returns an Ogg file in which another stream lacks its first frames and has the number of the stream before it.
// Both have 300 frames by STREAMINFO.
//
// Parameters:
//   - first: the number of pages of the first stream, or 0 for all of them.
//   - from: the number of the first frame of the other one.
//
// Returns:
//   - []byte: the file.
func jumped(first, from int) []byte {
	const size, frames = 300, 300

	layout, head := flactest.OggStream{Segments: 8, Serial: flactest.FLACSerial}, flactest.FixedInfo(size, frames*size)

	pages := layout.Pages(head, flactest.FixedRecording(321, 2, frames, size).Frames...)
	if first > 0 {
		pages = pages[:first]
	}

	later := layout.Pages(head, flactest.FixedRecording(322, 2, frames+200, size).Frames[from:]...)

	return slices.Concat(slices.Concat(pages, later)...)
}

// TestLenJumpedPages checks that Measure does not take the frames of another stream for more of the first one when only
// pages that its first look jumps over tell the two apart.
func TestLenJumpedPages(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		file []byte
		want int64
	}{
		// The first page of the other stream tells them apart.
		"a cut stream": {jumped(151, 256), 240},
		// So does the last page of the first one.
		"a whole stream": {jumped(0, 310), 300},
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(test.file))
		require.NoError(t, err, name)

		assert.Equal(t, test.want*300, walker.Position.Limit.Sample, name)
	}
}

// TestLenJumpedPagesErrors checks that Measure gives every read error while it reads those pages.
func TestLenJumpedPagesErrors(t *testing.T) {
	t.Parallel()

	requireReadErrors(t, jumped(151, 256), flactest.ReadSize)
}

// TestLenDamagedLastPage checks that Measure reads a file only once when its last page is cut off and the length in
// STREAMINFO is too low. That page then proves nothing, so the pages before it do not matter.
func TestLenDamagedLastPage(t *testing.T) {
	t.Parallel()

	const size, frames, readSize = 300, 4000, 1000

	pages := flactest.OggStream{Segments: 40, Serial: flactest.FLACSerial}.Pages(
		flactest.FixedInfo(size, frames/2*size), flactest.FixedRecording(323, 2, frames, size).Frames...,
	)
	file := slices.Concat(pages...)
	file = file[:len(file)-1]

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample)
	assert.Less(t, readsOf(t, file, readSize), 2*len(file)/readSize)
}

// TestOggLen checks the length where the numbers of the frames do not show that another stream follows. A first link
// with no frames has no length.
func TestOggLen(t *testing.T) {
	t.Parallel()

	const size = 80

	head, last := flactest.FixedInfo(size, 0), flactest.FixedRecording(212, 2, 500, size)
	third := flactest.OggStream{Segments: 3, Serial: flactest.OtherSerial}.Pages(head, last.Frames[300:]...)

	for name, tt := range map[string]struct {
		before  [][]byte
		frames  int
		missing int
	}{
		"after a single frame":           {nil, 1, 0},
		"with numbers that go on":        {nil, 2, 3},
		"with numbers that go down to 5": {nil, 400, 5},
		"after a link with no frames": {
			flactest.OggStream{Segments: 3, Serial: flactest.OtherSerial}.Pages(head, make([]byte, 300)), 40, 0,
		},
	} {
		first := flactest.FixedRecording(211, 2, tt.frames, size)
		walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(
			tt.before, flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, first.Frames...),
			flactest.OggStream{Segments: 3, Serial: flactest.LaterSerial}.Pages(head, last.Frames[tt.missing:]...), third,
		)...)))
		require.NoError(t, err, name)

		length := walker.Position.Limit.Sample
		assert.Equal(t, int64(tt.frames*size), length, name)

		for _, sample := range []int64{0, length - 1} {
			require.NoError(t, Find(t.Context(), walker, sample), name)

			got := play(walker).samples
			assert.True(t, slices.Equal(first.Samples[2*sample:], got[:len(first.Samples)-2*int(sample)]), name)
			assert.True(t, slices.Equal(last.Samples[2*300*size:], got[len(got)-2*200*size:]), name)
		}
	}
}

// TestOggLinkDamage damages the first pages of either of two streams that follow each other, in a byte that no frame
// needs. The first audio page counts as well. Every sample of both still plays, and the length is that of the first.
// That needs an intact page of the first one, or the intact first page of the second one.
func TestOggLinkDamage(t *testing.T) {
	t.Parallel()

	const size = 80

	for _, frames := range []int{3, 400} {
		first, later := flactest.FixedRecording(215, 2, frames, size), flactest.FixedRecording(216, 2, 300, size)
		pages := flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, 0), first.Frames...)
		next := flactest.OggStream{Segments: 6, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(size, 0), later.Frames...)

		for damage := range 1 << 6 {
			if frames == 3 && damage&0b11001 == 0b11001 {
				continue
			}

			for at, page := range slices.Concat(next[:2], next[50:51], pages[:min(3, len(pages))]) {
				page[6] = byte(damage >> at & 1)
			}

			for at, walker := range openBoth(t, slices.Concat(slices.Concat(pages, next)...)) {
				got := play(walker)
				assert.True(t, slices.Equal(slices.Concat(first.Samples, later.Samples), got.samples), "damage %#b", damage)
				assert.Equal(t, int64(at*frames*size), got.length, "damage %#b", damage)
			}
		}
	}
}

// TestOggLinkBoundary damages the end of a stream and the start of the next one at once, so that neither page is left.
// The second stream plays from its first intact page with audio, and the frame that the damage missed plays too.
func TestOggLinkBoundary(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(301, 2, 60, 80), flactest.FixedRecording(302, 2, 60, 80)
	head := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: []byte{0}})
	pages := slices.Concat(flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(head, first.Frames...)...)
	next := slices.Concat(flactest.OggStream{Segments: 6, Serial: flactest.LaterSerial}.Pages(head, later.Frames...)...)
	file := slices.Concat(pages, next)

	clear(file[len(pages)-20 : len(pages)+20])

	for at, walker := range openBoth(t, file) {
		got := play(walker)
		assert.Equal(t, int64(at*60*80), got.length)
		assert.Equal(t, int64(2*60-1), got.stats.Frames)
		assert.True(t, slices.Equal(later.Samples, got.samples[len(got.samples)-len(later.Samples):]))
	}
}

// TestOggLenRepeat checks that pages that come twice start no other stream, although the numbers start from 0 again.
func TestOggLenRepeat(t *testing.T) {
	t.Parallel()

	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), flactest.FixedRecording(214, 2, 40, 80).Frames...)

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[:9], pages[1:])...)))
	require.NoError(t, err)

	assert.Equal(t, int64(40*80), walker.Position.Limit.Sample)
}

// TestMeasureCost checks how often Measure reads and moves a file. Another link after the first one costs little. Another
// stream of the same link that goes on for longer is read about twice. One that lies between the pages of the FLAC
// stream is mostly passed over, even when its first page is damaged. A frame that ends with its page costs no move.
func TestMeasureCost(t *testing.T) {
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
		file := flactest.NewBrittleFile(slices.Concat(tt.file...))

		walker, err := openFile(t.Context(), file)
		require.NoError(t, err, name)

		assert.Equal(t, int64(600*80), walker.Position.Limit.Sample, name)
		assert.Less(t, math.MaxInt-file.Reads, tt.reads, name)
		assert.Less(t, math.MaxInt-file.Seeks, 40, name)
	}
}

// TestMeasureFramesAfter checks a native stream that follows an Ogg file without a whole frame. Its first frame is the
// first one of the file, although the last link before it has no FLAC stream. Read gives it after Measure.
func TestMeasureFramesAfter(t *testing.T) {
	t.Parallel()

	head, made := flactest.FixedInfo(20, 0), flactest.FixedRecording(220, 2, 8, 20)
	lost := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, flactest.Damaged(made.Frames[0]))

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(
		slices.Concat(lost...), flactest.OggDecoy(flactest.OggFirst), head, made.From(0),
	)))
	require.NoError(t, err)

	assert.Equal(t, int64(8*20), walker.Position.Limit.Sample)

	got, _ := flactest.ReadAll(walker.Read, 100)
	assert.Equal(t, made.Samples, got)
}

// TestMeasureJoined checks the length of a stream that starts inside a page with a whole frame, when another one
// follows it.
func TestMeasureJoined(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(217, 2, 200, 80), flactest.FixedRecording(218, 2, 50, 80)
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), first.Frames...)
	next := flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(80, 0), later.Frames...)

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[3:], next)...)[100:]))
	require.NoError(t, err)

	assert.Equal(t, int64(200*80), walker.Position.Limit.Sample)
}

// TestMeasureDamagedLink checks a file with two streams, the first of which has no whole page with audio. Measure still finds
// where the second one starts, so Read plays both. It also does when nothing is left of the audio of the first one.
func TestMeasureDamagedLink(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(27, 2, 6, 40), flactest.FixedRecording(28, 2, 6, 40)
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(40, 0), first.Frames...)
	next := flactest.OggStream{Segments: 255, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(40, 0), later.Frames...)

	pages[1][0] ^= 1

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages, next)...)))
	require.NoError(t, err)

	got := play(walker)
	assert.Equal(t, slices.Concat(first.Samples, later.Samples), got.samples)
	assert.Equal(t, int64(len(first.Samples)/2), got.length)

	clear(pages[1])

	walker, err = openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages, next)...)))
	require.NoError(t, err)
	assert.Equal(t, later.Samples, play(walker).samples)
}
