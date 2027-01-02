// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// TestPassSeen checks that damaged frames give silence for each header that was seen, although few bytes come before the
// next whole frame. Quiet frames can be that small between loud ones. Others can be missing before or after them.
func TestPassSeen(t *testing.T) {
	t.Parallel()

	// Each case has the numbers of the damaged frames and that of the whole one.
	for name, test := range map[string]struct {
		seen         []int64
		number, want int64
	}{
		"all of them":                        {sequence(5, 105), 105, 100 * 80},
		"and as many without a trace":        {sequence(5, 105), 156, 150 * 80},
		"after a part without a trace":       {sequence(65, 165), 165, 150 * 80},
		"on both sides of such a part":       {append(sequence(5, 25), sequence(100, 200)...), 300, 170 * 80},
		"none, and more than the limit":      {nil, 105, 50 * 80},
		"one again and again":                {slices.Repeat([]int64{150}, 200), 4000, 51 * 80},
		"a near one again and again":         {slices.Repeat([]int64{5}, 200), 4000, 51 * 80},
		"two in turn":                        {slices.Repeat([]int64{5, 6}, 200), 4000, 52 * 80},
		"two in turn, the later one first":   {slices.Repeat([]int64{6, 5}, 200), 4000, 52 * 80},
		"numbers above the whole frame":      {sequence(5000, 5200), 4000, 50 * 80},
		"such numbers before the others":     {append(sequence(5000, 5200), sequence(5, 105)...), 200, 150 * 80},
		"a wrong number among them":          {slices.Insert(sequence(5, 105), 50, 5000), 200, 150 * 80},
		"a wrong number after them":          {append(sequence(65, 165), 5000), 300, 150 * 80},
		"a wrong number after the near ones": {append(append(sequence(120, 161), sequence(5, 81)...), 130), 172, 167 * 80},
		"two wrong numbers before them":      {append([]int64{5000, 5001}, sequence(65, 165)...), 165, 150 * 80},
		"a wrong number between near and far ones": {
			slices.Concat(sequence(5, 11), []int64{70}, sequence(11, 101), sequence(200, 241)), 400, 187 * 80,
		},
		"a lower number after a part":    {append(sequence(65, 165), 5), 300, 151 * 80},
		"both with the same frames":      {append(sequence(65, 165), sequence(5, 105)...), 300, 210 * 80},
		"a whole frame that comes again": {sequence(60, 71), 64, 54 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Step: 80, Settled: true}

			stands.StandAfter(numbered(4, 80, false), 80)

			for _, number := range test.seen {
				stands.Miss(numbered(number, 80, false), 0)
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.number, 80, false), 1600, 10000))
			assert.Zero(t, stands.Finish())
		})
	}
}

// TestMissRepeat checks that damaged frames which come again and again do not let the silence at the end go further.
func TestMissRepeat(t *testing.T) {
	t.Parallel()

	stands := Position{Last: numbered(4, 80, false), Next: 5 * 80, Step: 80}

	for _, number := range append(slices.Repeat([]int64{20, 5}, 200), 250) {
		stands.Miss(numbered(number, 80, false), 0)
	}

	assert.EqualValues(t, 16*80, stands.Finish())
}

// TestMissOverlap checks that samples which two damaged frames share count once where the numbers count samples.
func TestMissOverlap(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 1, Settled: true}

	stands.StandAfter(numbered(0, 80, false), 1)

	for number := range int64(200) {
		stands.Miss(numbered(80+number, 80, false), 0)
	}

	assert.EqualValues(t, 279+50*80, stands.Pass(numbered(100000, 80, false), 0, 100))
}

// TestMissBlockSize checks how many samples a damaged frame counts for. That is no more than the maximum block size in
// STREAMINFO, unless a whole frame has shown a longer block or STREAMINFO says nothing.
func TestMissBlockSize(t *testing.T) {
	t.Parallel()

	// Each case has the block size of a whole frame and the maximum in STREAMINFO. Three damaged frames follow.
	for name, test := range map[string]struct {
		last, largest int
		want          int64
	}{
		"longer blocks after a short one": {16, 4096, 3 * 4096},
		"no STREAMINFO":                   {16, 0, 3 * 4096},
		"a wrong maximum":                 {4096, 16, 3 * 4096},
		"longer than a block can be":      {16, 80, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: test.largest, Step: 1, Settled: true}

			stands.StandAfter(numbered(0, test.last, false), 1)

			for number := range int64(3) {
				stands.Miss(numbered(int64(test.last)+number*4096, 4096, false), 0)
			}

			assert.Equal(t, test.want, stands.Finish())
		})
	}
}

// TestMissAfterMove checks that damaged frames right after a move give silence for all of their samples, although nothing
// shows a whole block there.
func TestMissAfterMove(t *testing.T) {
	t.Parallel()

	// Each case has what the numbers count, the size of a block, and whether the frames are marked as counting samples.
	for name, test := range map[string]struct {
		step   Numbering
		size   int
		marked bool
	}{
		"numbers that count samples":     {1, 80, false},
		"marked ones and a longer block": {16, 4096, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Step: test.step, Settled: true}
			size := int64(test.size)

			stands.MoveTo(size)

			for number := range int64(200) {
				stands.Miss(numbered(size+number*size, test.size, test.marked), 0)
			}

			assert.Equal(t, 200*size, stands.Finish())
		})
	}
}

// TestMissMixed checks that a damaged frame which is marked as one of a stream whose numbers count samples does not count
// where they count frames.
func TestMissMixed(t *testing.T) {
	t.Parallel()

	stands := Position{Last: numbered(4, 80, false), Next: 5 * 80, Step: 80}

	stands.Miss(numbered(5*80+10, 80, true), 0)
	assert.EqualValues(t, 50*80, stands.Pass(numbered(1000, 80, false), 0, 100))
}

// TestMissMixedOrder checks that the silence at the end goes on after such frames, whose numbers are far higher.
func TestMissMixedOrder(t *testing.T) {
	t.Parallel()

	stands := Position{Last: numbered(4, 80, false), Next: 5 * 80, Step: 80}

	stands.Miss(numbered(5*80, 80, true), 0)
	stands.Miss(numbered(6*80, 80, true), 0)

	for _, number := range sequence(7, 17) {
		stands.Miss(numbered(number, 80, false), 0)
	}

	assert.EqualValues(t, 12*80, stands.Finish())
}

// TestPassWrongSize checks that a damaged frame with a wrong large size counts for one block of the maximum size, wherever
// the others start and in whatever order they come.
func TestPassWrongSize(t *testing.T) {
	t.Parallel()

	below, above, growing := make([]frame.Header, 200), make([]frame.Header, 200), make([]frame.Header, 200)

	for at := range below {
		below[at] = numbered(int64(320+160*at), 80, false)
		above[at] = numbered(int64(16000+80*at), 80, false)
		growing[at] = numbered(80, 160*(at+1), false)
	}

	backwards := slices.Clone(below)
	slices.Reverse(backwards)

	wrong := numbered(80, 60000, false)

	// Each case has the damaged frames after the first block and the number of the whole one. Frames that are missing
	// without a trace add 50 blocks.
	for name, test := range map[string]struct {
		seen         []frame.Header
		number, want int64
	}{
		"others inside it":               {append([]frame.Header{wrong}, below...), 100000, 251 * 80},
		"the same backwards":             {append([]frame.Header{wrong}, backwards...), 100000, 251 * 80},
		"others before it":               {append(slices.Clone(below), wrong), 100000, 251 * 80},
		"others after the whole frame":   {append([]frame.Header{wrong}, above...), 16000, 51 * 80},
		"one number with growing blocks": {growing, 100000, 51 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: 80, Step: 1, Settled: true}

			stands.StandAfter(numbered(0, 80, false), 1)

			for _, header := range test.seen {
				stands.Miss(header, 0)
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.number, 80, false), 0, 10000))
		})
	}
}

// TestPassStartWrongSize checks that such a frame does not account for a gap at the start either.
func TestPassStartWrongSize(t *testing.T) {
	t.Parallel()

	stands := Position{Largest: 80, LargestFrame: 150, Step: 1, Settled: true}

	for at := range 200 {
		stands.Miss(numbered(0, 80*(at+1), false), int64(at))
	}

	assert.Zero(t, stands.Pass(numbered(16000, 80, false), 200, 100))
}

// TestMissUnmarked checks that damaged frames whose numbers count frames do not count where a marked whole frame follows.
// As samples, their numbers would lie before the gap.
func TestMissUnmarked(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 4096, Settled: true}

	stands.StandAfter(numbered(4, 4096, false), 4096)

	for _, number := range sequence(5, 205) {
		stands.Miss(numbered(number, 4096, false), 0)
	}

	assert.EqualValues(t, 50*4096, stands.Pass(numbered(1000*4096, 4096, true), 0, 10000))
}

// TestMissHighNumbers checks that damaged frames count when their numbers are too high to count frames, although the step
// still says that they do.
func TestMissHighNumbers(t *testing.T) {
	t.Parallel()

	const first = 1 << 31

	stands := Position{Step: 4096}

	stands.StandAfter(numbered(first, 4096, false), 4096)

	for number := range int64(100) {
		stands.Miss(numbered(first+(1+number)*4096, 4096, false), 0)
	}

	after := stands

	assert.EqualValues(t, 100*4096, stands.Finish())
	assert.EqualValues(t, 100*4096, after.Pass(numbered(first+101*4096, 4096, false), 0, 10000))
}

// TestPassLongBlocks checks that damaged frames count in full when a whole frame next to them shows that the maximum
// block size in STREAMINFO is too low.
func TestPassLongBlocks(t *testing.T) {
	t.Parallel()

	// Each case has the block sizes of the whole frames before and after the damaged ones.
	for name, test := range map[string]struct{ before, after int }{
		"the one after them":  {16, 4096},
		"the one before them": {4096, 16},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: 16, Step: 1, Settled: true}
			first := int64(test.before)

			stands.StandAfter(numbered(0, test.before, false), 1)

			for number := range int64(200) {
				stands.Miss(numbered(first+number*4096, 4096, false), 0)
			}

			assert.EqualValues(t, 200*4096, stands.Pass(numbered(first+200*4096, test.after, false), 0, 10000))
		})
	}
}

// TestMissCopied checks that a copy of a position keeps its damaged frames when the other one sees more of them.
func TestMissCopied(t *testing.T) {
	t.Parallel()

	stands := Position{Last: numbered(4, 80, false), Next: 5 * 80, Step: 80}

	for _, number := range sequence(60, 160) {
		stands.Miss(numbered(number, 80, false), 0)
	}

	other := stands

	for _, number := range sequence(160, 260) {
		other.Miss(numbered(number, 80, false), 0)
	}

	assert.EqualValues(t, 150*80, stands.Pass(numbered(400, 80, false), 0, 100))
	assert.EqualValues(t, 250*80, other.Pass(numbered(400, 80, false), 0, 100))
}

// TestFollow checks which damaged frames have a place in the order of the numbers. One wrong number does not keep out the
// frames after it, and two of them do.
func TestFollow(t *testing.T) {
	t.Parallel()

	// Each case has the numbers of the frames, whether the last one has a place, and the first and last number in order.
	// The audio is the place in the list of the frame that the order starts with, since each frame starts a byte later.
	for name, test := range map[string]struct {
		numbers     []int64
		fits        bool
		first, last int64
		audio       int64
	}{
		"one":                         {[]int64{3}, true, 3, 3, 0},
		"a later one":                 {[]int64{3, 7}, true, 3, 7, 0},
		"a lower one than the first":  {[]int64{8, 0}, true, 0, 0, 1},
		"a repeat of the only one":    {[]int64{3, 3}, true, 3, 3, 0},
		"a repeat of the last one":    {[]int64{3, 7, 7}, true, 3, 7, 0},
		"a repeat of one before it":   {[]int64{3, 7, 3}, false, 3, 7, 0},
		"one after a wrong number":    {[]int64{3, 90, 4}, true, 3, 4, 0},
		"one after two wrong numbers": {[]int64{3, 90, 91, 4}, false, 3, 91, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				seen damaged
				fits bool
			)

			for at, number := range test.numbers {
				fits = seen.follow(number, int64(at))
			}

			assert.Equal(t, test.fits, fits)
			assert.Equal(t, test.first, seen.rising.first)
			assert.Equal(t, test.last, seen.rising.number)
			assert.Equal(t, test.audio, seen.rising.audio)
		})
	}
}
