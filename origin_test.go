// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestLenForeign checks that frames of other data inside a stream do not change its length, whether their numbers are
// higher than its own or lower. Bytes tell a jump to such numbers from damaged frames.
func TestLenForeign(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other, third := fixedStream(142, 2, frames, size), fixedStream(143, 2, 700, size), fixedStream(144, 2, 910, size)

	part := func(from, to int) [][]byte { return made.frames[from:to] }

	// foreign returns ten frames of other data.
	foreign := func(from int) [][]byte { return third.frames[from : from+10] }

	// lost holds the bytes of ten damaged frames.
	lost := slices.Repeat([][]byte{make([]byte, len(made.frames[0]))}, 10)

	long := [][]byte{noise(145, 2, 5*size, 16).frame(0)}

	// These frames are cut short, longer or smaller than those of the stream.
	cut := append(slices.Clone(third.frames[900:909]), third.frames[909][:len(third.frames[909])/2])
	low, small := fixedStream(174, 2, 300, 2*size).frames[290:], fixedStream(175, 2, 40, 16).frames[20:]

	wide := make([][]byte, 0, 10)
	for number := range uint64(10) {
		wide = append(wide, noise(146+number, 2, 5*size, 16).frame(900+number))
	}

	// The numbers of these frames count samples, and nothing in the frames says so.
	counted := make([][]byte, 0, 10)
	for number := range uint64(10) {
		counted = append(counted, noise(178+number, 2, size, 16).frame((900+number)*size))
	}

	for name, test := range map[string]struct {
		audio [][]byte
		after [][]byte
		want  int64
	}{
		"higher":                      {slices.Concat(part(0, 300), foreign(900), part(310, 600)), nil, frames},
		"higher between two frames":   {slices.Concat(part(0, 300), foreign(900), part(300, 600)), nil, frames},
		"higher near the end":         {slices.Concat(part(0, 580), foreign(900), part(590, 600)), nil, frames},
		"higher with longer blocks":   {slices.Concat(part(0, 50), wide, part(60, 600)), nil, frames},
		"higher after damaged frames": {slices.Concat(part(0, 50), lost, lost, lost, foreign(900), part(90, 600)), nil, frames},
		"longer after damaged frames": {slices.Concat(part(0, 50), slices.Repeat(lost, 10), wide, part(160, 600)), nil, frames},
		"higher soon after lower":     {slices.Concat(part(0, 50), foreign(20), part(60, 100), foreign(900), part(110, 600)), nil, frames},
		"lower before damaged frames": {slices.Concat(part(0, 300), foreign(20), lost, lost, lost, part(340, 600)), nil, frames},
		"higher before a repeat":      {slices.Concat(part(0, 300), foreign(900), part(310, 600)), part(100, 200), frames},
		"higher, then a repeat":       {slices.Concat(part(0, 50), foreign(900), part(10, 600)), nil, frames},
		"higher, repeat, new stream":  {slices.Concat(part(0, 50), foreign(900), part(10, 600)), other.frames, frames},
		"longer, then a repeat":       {slices.Concat(part(0, 50), wide, part(10, 600)), nil, frames},
		"one foreign, then a repeat":  {slices.Concat(part(0, 180), third.frames[900:901], part(26, 291)), part(200, 250), 291},
		"higher between two repeats":  {part(0, 600), slices.Concat(part(100, 200), foreign(900), part(195, 210)), frames},
		"higher between two copies":   {slices.Concat(part(0, 600), foreign(900), part(10, 600)), nil, frames},
		"higher inside a repeat":      {slices.Concat(part(0, 325), foreign(900), part(335, 600)), part(250, 385), frames},
		"lower where a repeat ends":   {slices.Concat(part(0, 500), foreign(420), part(510, 600)), part(450, 505), frames},
		"in range inside a repeat":    {slices.Concat(part(0, 325), foreign(500), part(335, 600)), part(250, 385), frames},
		"lower":                       {slices.Concat(part(0, 300), foreign(20), part(310, 600)), nil, frames},
		"lower between two frames":    {slices.Concat(part(0, 300), foreign(20), part(300, 600)), nil, frames},
		"lower near the end":          {slices.Concat(part(0, 500), foreign(20), part(510, 600)), nil, frames},
		"lower before a repeat":       {slices.Concat(part(0, 500), foreign(20), part(510, 600)), part(100, 200), frames},
		"lower long before a repeat":  {slices.Concat(part(0, 400), foreign(20), part(410, 600)), part(165, 180), frames},
		"a repeat up to lower ones":   {slices.Concat(part(0, 540), foreign(20), part(550, 600)), part(500, 540), frames},
		"lower before another stream": {slices.Concat(part(0, 500), foreign(20), part(510, 600)), other.frames, frames},
		"longer before a new stream":  {slices.Concat(part(0, 300), low, part(310, 600)), other.frames, frames},
		"longer before a repeat":      {slices.Concat(part(0, 300), low, part(310, 600)), part(100, 200), frames},
		"cut short, then a repeat":    {slices.Concat(part(0, 50), cut, part(10, 600)), nil, frames},
		"around the end":              {slices.Concat(part(0, 50), foreign(595), part(10, 600)), nil, frames},
		"right after the end":         {slices.Concat(part(0, 50), foreign(600), part(10, 600)), nil, frames},
		"numbers of a later part":     {slices.Concat(part(0, 190), foreign(279), part(190, 270), foreign(520), part(280, 600)), nil, frames},
		"a repeat up to the gap":      {slices.Concat(part(0, 260), foreign(110), part(270, 600)), part(230, 260), frames},
		"a repeat of both parts":      {slices.Concat(part(0, 300), small, part(320, 600)), part(250, 400), frames},
		"samples in their numbers":    {slices.Concat(part(0, 300), counted, part(290, 600)), nil, frames},
		"those after a repeat":        {part(0, 600), slices.Concat(part(100, 200), counted), frames},
		"a repeat below a gap":        {slices.Concat(part(0, 100), part(200, 600)), part(50, 80), frames},
		"higher after a gap":          {slices.Concat(part(0, 200), part(300, 600), foreign(900), part(350, 400)), nil, frames},
		"lower after a gap":           {slices.Concat(part(0, 100), part(200, 600)), foreign(95), frames},
		"some that seem to go on":     {slices.Concat(part(0, 300), small, part(320, 460), foreign(450), part(305, 600)), nil, frames},
		"higher long before a gap":    {slices.Concat(part(0, 150), foreign(230), part(160, 300), part(320, 600)), nil, frames},
		"in two places":               {slices.Concat(part(0, 200), foreign(20), part(210, 500), foreign(900), part(510, 600)), nil, frames},
		"a longer block before that":  {long, slices.Concat(other.frames[:1], lost[:3], other.frames[4:]), 5},
		"another stream with lower":   {part(0, 300), slices.Concat(other.frames[7:400], foreign(20), other.frames[410:]), 300},
		"another stream with higher":  {part(0, 300), slices.Concat(other.frames[7:200], foreign(900), other.frames[210:]), 300},
		"another stream with damage":  {part(0, 300), slices.Concat(other.frames[7:295], lost, other.frames[305:]), 300},
		"another stream after a part": {part(0, 300), slices.Concat(foreign(900), third.frames[200:]), 300},
		"another stream with a gap":   {part(0, 100), slices.Concat(other.frames[7:150], other.frames[400:]), 100},
		"a repeat of the one before":  {slices.Concat(part(0, 300), foreign(900), part(310, 600)), part(299, 300), frames},
		"a repeat of a lost frame":    {slices.Concat(part(0, 300), lost, part(310, 600)), part(305, 306), frames},
	} {
		for _, total := range []uint64{0, uint64(test.want) * size} {
			info := fixedInfo(size, total)

			for format, file := range map[string][]byte{
				"native": slices.Concat(info, slices.Concat(test.audio...)),
				"ogg":    slices.Concat(flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(info, test.audio...)...),
			} {
				decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(file, slices.Concat(test.after...))))
				require.NoError(t, err, name)

				length, _ := decoder.Len()
				assert.Equal(t, test.want*size, length, "%s, %s, total %d", name, format, total)
			}
		}
	}
}

// TestLenForeignClose checks frames of other data whose numbers lie close to those of the stream around them, or whose
// place the stream repeats. The length in STREAMINFO or the pages of an Ogg file then show that the stream goes on.
func TestLenForeignClose(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, third := fixedStream(156, 2, frames, size), fixedStream(157, 2, 910, size)

	for name, test := range map[string]struct {
		from, back int
		total      uint64
		ogg        bool
	}{
		"below in ogg":                   {from: 40, back: 50, total: 0, ogg: true},
		"above in ogg":                   {from: 55, back: 60, total: 0, ogg: true},
		"lower before a repeat in ogg":   {from: 20, back: 40, total: 0, ogg: true},
		"higher before a repeat":         {from: 900, back: 40, total: frames * size, ogg: false},
		"higher before a repeat, in ogg": {from: 900, back: 40, total: frames * size, ogg: true},
	} {
		info := fixedInfo(size, test.total)
		audio := slices.Concat(made.frames[:50], third.frames[test.from:test.from+10], made.frames[test.back:])

		file := slices.Concat(info, slices.Concat(audio...))
		if test.ogg {
			file = slices.Concat(flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(info, audio...)...)
		}

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestLenForeignBlocks checks the same when those frames also have another block size, so that their numbers count
// something else. The header after the last of them is one of the stream's own, and does not show what theirs count.
func TestLenForeignBlocks(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(160, 2, frames, size)

	for _, block := range []int{16, 40, 160, 400} {
		foreign := fixedStream(161, 2, 300, block)

		for _, place := range []struct{ at, from, count int }{{50, 20, 10}, {560, 20, 10}, {300, 200, 10}, {300, 250, 50}} {
			run := foreign.frames[place.from : place.from+place.count]
			audio := slices.Concat(fixedInfo(size, 0), slices.Concat(made.frames[:place.at]...), slices.Concat(run...))

			decoder, err := Open(t.Context(), bytes.NewReader(append(audio, made.from(place.at+place.count)...)))
			require.NoError(t, err)

			length, _ := decoder.Len()
			assert.Equal(t, int64(frames*size), length, "blocks of %d, %+v", block, place)
		}
	}

	// A frame of the stream lies between each two runs of foreign ones here.
	foreign := fixedStream(172, 2, 320, 2*size)
	audio := slices.Concat(
		made.frames[:300], foreign.frames[280:286], made.frames[300:301], foreign.frames[272:278],
		made.frames[301:302], foreign.frames[304:314], made.frames[302:],
	)

	decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(frames*size), length)
}

// TestLenRepeatJump checks that a repeat that goes over a jump in the numbers does not end the stream before that jump.
func TestLenRepeatJump(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(194, 2, frames, size).frames

	// The blocks of this stream get longer although its numbers count frames.
	longer := slices.Concat(made[:100], fixedStream(195, 2, frames-1, 2*size).frames[100:], made[frames-1:])

	for name, audio := range map[string][][]byte{
		"a gap":              slices.Concat(made[:100], made[200:400], made[50:100], made[200:]),
		"a gap, at the end":  slices.Concat(made[:100], made[200:], made[50:100], made[200:300]),
		"two gaps":           slices.Concat(made[:100], made[120:150], made[200:400], made[50:100], made[120:150], made[200:]),
		"longer blocks":      slices.Concat(longer[:300], longer[50:]),
		"those, at the end":  slices.Concat(longer, longer[90:110]),
		"foreign and a gap":  slices.Concat(made[:50], longer[230:240], made[60:100], made[120:300], made[80:100], made[120:]),
		"a gap, then no gap": slices.Concat(made[:100], made[200:400], made[50:]),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, 0), slices.Concat(audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestSurveyAssign checks what an origin takes over from a stretch.
func TestSurveyAssign(t *testing.T) {
	t.Parallel()

	found := surveyOf(nil, [2]int64{0, 50}, [2]int64{10, 30}, [2]int64{90, 95}, [2]int64{40, 50}, [2]int64{20, 25}, [2]int64{99, 100})

	for at, test := range []struct{ index, top, since int }{{0, 0, 0}, {0, 0, 0}, {1, 2, 30}, {0, 3, 0}, {1, 2, 30}, {2, 5, 50}} {
		if at > 0 {
			found.assign(at, test.index)
		}

		got := found.origins[test.index]

		assert.Equal(t, test.index, found.stretches[at].origin, "stretch %d", at)
		assert.Equal(t, test.top, got.top, "stretch %d", at)
		assert.Equal(t, int64(test.since)*80, got.since, "stretch %d", at)
	}
}

// TestSurveyCut checks how far the last stretch goes when frames after it are not told apart.
func TestSurveyCut(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		// total is the length in STREAMINFO, and limit is where the file ends, both in frames.
		total, limit int64
		// foreign reports whether the last stretch is, and moved whether it goes up to that end.
		foreign, moved bool
	}{
		"higher":                      {0, 120, false, true},
		"as high":                     {0, 100, false, true},
		"lower":                       {0, 60, false, false},
		"lower after foreign frames":  {0, 60, true, true},
		"at the length":               {100, 60, true, false},
		"at the length, and so is it": {100, 100, true, true},
		"past the length":             {60, 60, false, true},
	} {
		found := surveyOf([]int{0, 1}, [2]int64{0, 50}, [2]int64{40, 100})
		found.total, found.origins[1].foreign = test.total*partBlock, test.foreign

		limit, last := place{offset: 900 * frameBytes, sample: test.limit * partBlock}, &found.stretches[1]

		found.cut(limit)

		// The stream itself goes on after foreign frames and those past the length.
		assert.Equal(t, test.moved, last.end == limit, name)
		assert.Equal(t, test.moved && (test.foreign || test.total > 0), last.origin == 0, name)
	}
}

// TestSurveyMerge checks that two origins become one with the highest stretch of both.
func TestSurveyMerge(t *testing.T) {
	t.Parallel()

	for _, last := range []int64{70, 90} {
		found := surveyOf([]int{0, 1, 2}, [2]int64{0, 50}, [2]int64{60, 80}, [2]int64{last - 5, last})

		assert.Equal(t, 1, found.merge(3, 1), "none yet")
		assert.Equal(t, 1, found.merge(1, 2))
		assert.Equal(t, 1, found.stretches[2].origin)
		assert.Equal(t, int64(max(last, 80)*80), found.stretches[found.origins[1].top].next)
		assert.Equal(t, 0, found.stretches[0].origin)
		assert.False(t, found.owns(2), "none has it any more")
	}
}

// TestSurveySource checks that a stretch goes on only from the highest one of an origin. Bytes that hold frames of that
// origin are not lost ones. Those of another origin can be, since foreign frames can take the place of others.
func TestSurveySource(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		ranges  [][2]int64
		origins []int
		want    int
	}{
		"frames in the place of others":    {[][2]int64{{0, 50}, {90, 100}, {60, 70}}, []int{0, 1}, 0},
		"more missing than those replaced": {[][2]int64{{0, 50}, {90, 100}, {72, 80}}, []int{0, 1}, 2},
		"a repeat before the gap":          {[][2]int64{{0, 50}, {10, 20}, {60, 70}}, []int{0, 0}, 1},
		"right after a repeat":             {[][2]int64{{0, 50}, {10, 20}, {20, 30}}, []int{0, 0}, 1},
		"the stream after foreign frames":  {[][2]int64{{0, 50}, {60, 70}, {50, 90}, {95, 97}}, []int{0, 1, 0}, 2},
		"after both, the last one":         {[][2]int64{{0, 50}, {52, 59}, {60, 70}}, []int{0, 1}, 1},
		"after lower ones":                 {[][2]int64{{100, 150}, {10, 20}, {160, 170}}, []int{0, 1}, 0},
	} {
		found := surveyOf(test.origins, test.ranges...)

		assert.Equal(t, test.want, found.source(len(test.origins)), name)
	}
}

// TestSurveyOwns checks what speaks against an origin that the numbers jump to. A repeat that goes over the jump does
// not.
func TestSurveyOwns(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		ranges  [][2]int64
		origins []int
		want    bool
	}{
		"nothing":                     {[][2]int64{{0, 50}, {90, 100}}, []int{0, 1}, true},
		"a repeat below the jump":     {[][2]int64{{0, 50}, {90, 100}, {10, 40}}, []int{0, 1, 0}, true},
		"the stream goes on":          {[][2]int64{{0, 50}, {90, 100}, {40, 60}}, []int{0, 1, 0}, false},
		"it ends where it jumped":     {[][2]int64{{0, 50}, {90, 100}, {40, 50}}, []int{0, 1, 0}, false},
		"it jumps again":              {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {90, 120}}, []int{0, 1, 0, 1}, true},
		"it goes on, then jumps":      {[][2]int64{{0, 50}, {90, 100}, {40, 60}, {90, 120}}, []int{0, 1, 0, 1}, false},
		"it jumps to other ones":      {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {70, 80}}, []int{0, 1, 0, 2}, false},
		"it jumps to higher ones":     {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {120, 130}}, []int{0, 1, 0, 2}, false},
		"it goes on after both jumps": {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {90, 100}, {45, 55}}, []int{0, 1, 0, 1, 0}, false},
	} {
		found := surveyOf(test.origins, test.ranges...)

		assert.Equal(t, test.want, found.owns(1), name)
	}

	// The second of two jumps is in the repeat too.
	twice := []int{0, 1, 2, 0, 1, 2}
	found := surveyOf(twice, [2]int64{0, 50}, [2]int64{60, 70}, [2]int64{90, 100}, [2]int64{40, 50}, [2]int64{60, 70}, [2]int64{90, 95})

	assert.True(t, found.owns(2))
}
