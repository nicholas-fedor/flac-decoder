// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/frame"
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

	// streams holds the frames of each stream. total is the length in STREAMINFO, and want is the one that Measure
	// finds. Both count frames.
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

					// Each seek starts before the walker has looked at every header.
					walker := checkLength(t, file, int64(test.want*partBlock))

					requireAt(t, walker, made, int64(number*partBlock), "after Measure")
				}
			})
		}
	}
}

// TestVideoErrors checks that Measure gives every read error while it finds the end of a stream with a video beside it.
func TestVideoErrors(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(311, 2, 40, 300).Frames, flactest.FixedRecording(312, 2, 12, 300).Frames
	data := flactest.OggVideo(flactest.FixedInfo(partBlock, 40*300), func(int, int) int { return 3000 }, other, made[1:])

	requireReadErrors(t, data, flactest.ReadSize)
}

// TestStretchCount checks what the header right after the first frame of a stretch shows about their numbers.
func TestStretchCount(t *testing.T) {
	t.Parallel()

	// step is what the numbers count before the second header is known, and want is what they count after that.
	for name, test := range map[string]struct {
		first, next frame.Header
		step        timeline.Numbering
		want        timeline.Numbering
	}{
		"frames, as before":            {numbered(5, 80, false), numbered(6, 80, false), 80, 80},
		"frames in the first blocks":   {numbered(5, 80, false), numbered(6, 80, false), 160, 160},
		"frames after sample numbers":  {numbered(5, 80, false), numbered(6, 80, false), 1, 80},
		"samples after frame numbers":  {numbered(400, 80, false), numbered(480, 80, false), 80, 1},
		"nothing where one is missing": {numbered(5, 80, false), numbered(7, 80, false), 1, 1},
		"nothing with marked ones":     {numbered(400, 80, true), numbered(480, 80, true), 80, 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			row := rowOf(0, test.step, test.first)
			row.count(test.next)

			assert.Equal(t, test.want, row.step)
			assert.Equal(t, test.first.FirstSample(int(test.want)), row.first.Sample)
			assert.Equal(t, row.first.Sample, row.last.Sample)
		})
	}

	// The number of the next frame is a block above that of the first one here.
	row := rowOf(0, 80, numbered(5, 80, false), numbered(84, 80, false))
	row.count(numbered(85, 80, false))

	assert.Equal(t, timeline.Numbering(80), row.step)
	assert.Equal(t, int64(84), row.last.Header.Number)
}

// TestStretchGoesOn checks which header is the next one of a stretch.
func TestStretchGoesOn(t *testing.T) {
	t.Parallel()

	// next is the header that comes after the stretch.
	for name, test := range map[string]struct {
		row  stretch
		next frame.Header
		want bool
	}{
		"the next frame":            {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 80, false), true},
		"a missing frame":           {rowOf(0, 80, numbered(5, 80, false)), numbered(7, 80, false), false},
		"a shorter last frame":      {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 40, false), true},
		"a longer frame":            {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 81, false), false},
		"one after a shorter frame": {rowOf(0, 80, numbered(5, 80, false), numbered(6, 40, false)), numbered(7, 40, false), false},
		"the next sample":           {rowOf(0, 1, numbered(400, 80, false)), numbered(480, 200, false), true},
		"a missing sample":          {rowOf(0, 1, numbered(400, 80, false)), numbered(481, 80, false), false},
		"the next marked one":       {rowOf(0, 80, numbered(400, 80, true)), numbered(480, 200, true), true},
		"unmarked after marked":     {rowOf(0, 1, numbered(400, 80, true)), numbered(480, 80, false), false},
		"marked after unmarked":     {rowOf(0, 80, numbered(400, 80, false)), numbered(480, 80, true), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.row.goesOn(test.next))
		})
	}
}

// TestStretchLeads checks when a stretch can go on where another one ends. The bytes that are lost between the two have
// to be at least half of what the missing frames would take, apart from one that can be gone without a trace.
func TestStretchLeads(t *testing.T) {
	t.Parallel()

	// Ten frames with the numbers 0 to 9.
	frames := make([]frame.Header, 0, 10)
	for number := range int64(10) {
		frames = append(frames, numbered(number, 80, false))
	}

	whole := rowOf(0, 80, frames...)
	ended := rowOf(0, 80, append(slices.Clone(frames[:9]), numbered(9, 40, false))...)

	// These two frames take up 50 bytes each.
	small := rowOf(1100, 80, numbered(14, 80, false), numbered(15, 80, false))
	small.last.Stream -= 50
	small.end.Stream -= 100

	single := rowOf(1100, 80, numbered(14, 80, false))
	single.end.Stream -= 50

	// lost is the number of bytes between the two stretches.
	for name, test := range map[string]struct {
		before stretch
		next   stretch
		lost   int64
		want   bool
	}{
		"the next frame":                  {whole, rowOf(1000, 80, numbered(10, 80, false)), 0, true},
		"a lower number":                  {whole, rowOf(1000, 80, numbered(9, 80, false)), 500, false},
		"one gone without a trace":        {whole, rowOf(1000, 80, numbered(11, 80, false)), 0, true},
		"two gone without a trace":        {whole, rowOf(1000, 80, numbered(12, 80, false)), 0, false},
		"half the bytes of three":         {whole, rowOf(1150, 80, numbered(14, 80, false)), 150, true},
		"fewer bytes than that":           {whole, rowOf(1149, 80, numbered(14, 80, false)), 149, false},
		"one frame, then half of another": {rowOf(0, 80, frames[0]), rowOf(150, 80, numbered(3, 80, false)), 50, true},
		"one frame, then less of another": {rowOf(0, 80, frames[0]), rowOf(149, 80, numbered(3, 80, false)), 49, false},
		"numbers that count samples":      {whole, rowOf(1000, 1, numbered(800, 80, false)), 0, false},
		"half the bytes of smaller ones":  {whole, small, 75, true},
		"fewer bytes than those":          {whole, small, 74, false},
		"half of them after smaller ones": {small, rowOf(1300, 80, numbered(20, 80, false), numbered(21, 80, false)), 75, true},
		"before a single small one":       {whole, single, 100, false},
		"marked sample numbers":           {whole, rowOf(1000, 80, numbered(800, 80, true)), 0, false},
		"marked ones on both sides": {
			rowOf(0, 80, numbered(0, 200, true)), rowOf(150, 80, numbered(600, 80, true)), 50, true,
		},
		"a shorter last frame":        {whole, rowOf(1000, 80, numbered(10, 40, false)), 0, true},
		"a longer frame":              {whole, rowOf(1000, 80, numbered(10, 160, false)), 0, false},
		"shorter frames":              {whole, rowOf(1000, 80, numbered(10, 40, false), numbered(11, 40, false)), 0, false},
		"a frame after a shorter one": {ended, rowOf(1000, 80, numbered(10, 80, false)), 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.before.leads(&test.next, test.lost))
		})
	}
}

// TestStretchShare checks how many bytes some samples of a stretch take up, whatever the sizes of its blocks.
func TestStretchShare(t *testing.T) {
	t.Parallel()

	// The numbers count samples, and each frame has 100 bytes.
	row := rowOf(0, 1, numbered(1000, 118, true), numbered(1118, 130, true), numbered(1248, 152, true))

	// from and to are the bounds of the samples, and want is the number of bytes.
	for name, test := range map[string]struct{ from, to, want int64 }{
		"all of them":      {0, 2000, 300},
		"the first half":   {1000, 1200, 150},
		"a quarter inside": {1100, 1200, 75},
		"none":             {1400, 1500, 0},
		"none before it":   {0, 1000, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, row.share(test.from, test.to))
		})
	}
}
