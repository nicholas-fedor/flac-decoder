// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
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
		{"old variable above 31 bits", false, 16, 100, Unknown, []met{{1<<31 - 100, 100, 0, 1 << 31}, {1 << 31, 50, 0, 1<<31 + 50}, {1<<31 + 70, 30, 20, 1<<31 + 100}}},
		{"old variable joined above 31 bits", false, 0, 0, Unknown, []met{{1 << 31, 100, 0, 1<<31 + 100}, {1<<31 + 100, 50, 0, 1<<31 + 150}}},
		{"first frame lost", false, 100, 100, 0, []met{{1, 100, 100, 200}, {2, 100, 0, 300}}},
		{"only the last frame", false, 100, 100, 0, []met{{3, 40, 300, 340}}},
		{"joined", false, 0, 0, Unknown, []met{{7, 100, 0, 800}, {8, 100, 0, 900}, {10, 100, 100, 1100}}},
		{"wrong STREAMINFO", false, 20, 20, 0, []met{{0, 100, 0, 100}, {2, 100, 100, 300}}},
		{"wrong STREAMINFO when joined", false, 200, 200, Unknown, []met{{7, 100, 0, 1500}, {8, 100, 0, 900}}},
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
				stands Position
				info   metadata.StreamInfo
			)

			info.MinBlockSize, info.MaxBlockSize = tt.smallest, tt.largest

			stands.MoveTo(tt.start)
			stands.Guess(numbered(tt.frames[0].number, tt.frames[0].blockSize, tt.variable), info)

			for _, want := range tt.frames {
				header := numbered(want.number, want.blockSize, tt.variable)
				if stands.Step.Restarts(stands.Last, header) {
					stands.restart(header)
				}

				missing := stands.Pass(header, 0, 0)
				assert.Equal(t, want, met{want.number, want.blockSize, missing, stands.Next})
			}
		})
	}
}

// TestPassBroken checks which numbers do not fit to those before them. Damaged frames leave their bytes in the file, and
// half as many as the frames had are enough. One frame can be gone without a trace. Numbers that fit give silence for the
// whole gap.
func TestPassBroken(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		number int64
		lost   int64
		want   bool
		silent int64
	}{
		"the next frame":               {6, 0, false, 0},
		"one frame gone":               {7, 0, false, 80},
		"two gone":                     {8, 0, true, 2 * 80},
		"two gone, with bytes":         {8, 50, false, 2 * 80},
		"two gone, with fewer bytes":   {8, 49, true, 2 * 80},
		"a hundred damaged":            {106, 10000, false, 100 * 80},
		"a jump after a damaged frame": {900, 100, true, 50 * 80},
	} {
		stands := Position{Step: 80, Settled: true}
		stands.MoveTo(5 * 80)
		stands.Pass(numbered(5, 80, false), 0, 0)
		require.False(t, stands.Broken, name)

		assert.Equal(t, test.silent, stands.Pass(numbered(test.number, 80, false), test.lost, 100), name)
		assert.Equal(t, test.want, stands.Broken, name)

		stands.Pass(numbered(test.number+1, 80, false), 0, 100)
		assert.Equal(t, test.want, stands.Broken, "%s, one frame later", name)

		stands.MoveTo(0)
		assert.False(t, stands.Broken, "%s, after a move", name)
	}

	// The first frame after a move can come at any distance.
	stands := Position{Step: 80, Settled: true}
	stands.Pass(numbered(5000, 80, false), 0, 0)
	assert.False(t, stands.Broken)

	// One with the next number lacks nothing before it, whatever the blocks suggest.
	stands = Position{Step: 80, Settled: true}
	stands.MoveTo(5 * 80)
	stands.Pass(numbered(5, 16, false), 0, 0)
	assert.Zero(t, stands.Pass(numbered(6, 16, false), 0, 100))

	// Three frames are gone after one with a longer block.
	stands = Position{Step: 80, Settled: true}
	stands.MoveTo(5 * 80)
	stands.Pass(numbered(5, 160, false), 0, 0)
	stands.Pass(numbered(10, 80, false), 0, 100)
	assert.True(t, stands.Broken)
}

// TestPassSeen checks that damaged frames give silence for each header that was seen, although few bytes come before the
// next whole frame. Quiet frames can be that small between loud ones. Others can be missing before or after them.
func TestPassSeen(t *testing.T) {
	t.Parallel()

	// Each case has damaged frames in a row, and then a whole one.
	for name, test := range map[string]struct {
		first, seen, number int64
		want                int64
	}{
		"all of them":                   {5, 100, 105, 100 * 80},
		"and as many without a trace":   {5, 100, 156, 150 * 80},
		"after a part without a trace":  {65, 100, 165, 150 * 80},
		"none, and more than the limit": {5, 0, 105, 50 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Step: 80, Settled: true}

			stands.StandAfter(numbered(4, 80, false), 80)

			for number := range test.seen {
				stands.Miss(numbered(test.first+number, 80, false))
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.number, 80, false), 1600, 10000))
			assert.Zero(t, stands.Finish())
		})
	}
}

// TestMaxSilence checks which of the two limits of a silence holds, and which block size counts.
func TestMaxSilence(t *testing.T) {
	t.Parallel()

	noRate := numbered(0, 4096, false)
	noRate.SampleRate = 0

	slow := numbered(0, 65535, false)
	slow.SampleRate = 8000

	tests := []struct {
		name         string
		last, header frame.Header
		want         int64
	}{
		{"blocks", numbered(0, 4096, false), numbered(1, 16, false), 50 * 4096},
		{"seconds", numbered(0, 16384, false), numbered(1, 16, false), 5 * 44100},
		{"no sample rate", noRate, noRate, 50 * 4096},
		{"a block longer than that", slow, slow, 65535},
		{"no frame before", numbered(0, 0, false), numbered(1, 16, false), 50 * 16},
	}

	for _, tt := range tests {
		stands := Position{Last: tt.last, Step: 1, Settled: true}
		assert.Equal(t, tt.want, stands.maxSilence(tt.header), tt.name)
	}
}

// TestKeep checks that a move goes back to what the numbers counted at the last Keep, and that before any the step stays.
func TestKeep(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 80, Settled: true}

	stands.MoveTo(0)
	assert.Equal(t, Numbering(80), stands.Step)
	assert.False(t, stands.Final())

	stands.Keep()
	stands.restart(numbered(0, 20, false))
	assert.Equal(t, Numbering(20), stands.Step)
	assert.False(t, stands.Settled)

	stands.MoveTo(0)
	assert.Equal(t, Numbering(80), stands.Step)
	assert.True(t, stands.Settled)
	assert.True(t, stands.Final())
}

// TestPositionMiss checks which damaged frames give silence at the end. Any number of them in a row give it for all of
// their samples. One that starts before the next sample or too far after the others gives none. Neither does one before
// the first whole frame.
func TestPositionMiss(t *testing.T) {
	t.Parallel()

	// Each case has a number of damaged frames in a row after a whole one, and then another damaged one.
	for name, test := range map[string]struct {
		step  Numbering
		inRow int64
		then  frame.Header
		want  int64
	}{
		"the next frame":                        {80, 0, numbered(5, 80, false), 80},
		"a later frame":                         {80, 0, numbered(7, 80, false), 3 * 80},
		"the last within reach":                 {80, 0, numbered(55, 80, false), 51 * 80},
		"one beyond that":                       {80, 0, numbered(56, 80, false), 0},
		"an earlier frame":                      {80, 0, numbered(4, 80, false), 0},
		"before any frame proved":               {0, 0, numbered(5, 80, false), 0},
		"after a row, the last within reach":    {80, 200, numbered(255, 80, false), 251 * 80},
		"after a row, one beyond that":          {80, 200, numbered(256, 80, false), 200 * 80},
		"after a row, a lower number":           {80, 200, numbered(150, 80, false), 146 * 80},
		"after a row, a block longer than that": {80, 200, numbered(205, 52*80, false), 200 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: 80, Last: numbered(4, 80, false), Next: 5 * 80, Step: test.step}

			for number := range test.inRow {
				stands.Miss(numbered(5+number, 80, false))
			}

			stands.Miss(test.then)
			assert.Equal(t, test.want, stands.Finish())
			assert.Equal(t, 5*80+test.want, stands.Next)
			assert.Zero(t, stands.Finish())
		})
	}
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
				stands.Miss(numbered(int64(test.last)+number*4096, 4096, false))
			}

			assert.Equal(t, test.want, stands.Finish())
		})
	}
}

// TestMissConfirmed checks that a damaged frame after the end that STREAMINFO confirms gives silence only when a whole
// frame follows. The length is then wrong.
func TestMissConfirmed(t *testing.T) {
	t.Parallel()

	for total, want := range map[int64]int64{0: 80, 4 * 80: 80, 5 * 80: 0, 6 * 80: 80} {
		stands := Position{Total: total, Step: 80}

		stands.MoveTo(5 * 80)
		stands.Miss(numbered(5, 80, false))
		assert.Equal(t, want, stands.Finish(), "a length of %d", total)

		stands.StandAfter(numbered(4, 80, false), 80)
		stands.Miss(numbered(5, 80, false))
		assert.Equal(t, int64(51*80), stands.Pass(numbered(105, 80, false), 0, 100), "a length of %d", total)
	}
}

// TestSettle checks what the numbers of two frames show, and whether the two can be in a row.
func TestSettle(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		header  frame.Header
		step    Numbering
		settled bool
		inRow   bool
	}{
		"the next number":           {numbered(6, 80, false), 80, true, true},
		"most of a block further":   {numbered(84, 80, false), 80, true, true},
		"a block further":           {numbered(85, 80, false), 1, false, true},
		"more than a block further": {numbered(86, 80, false), 7, false, false},
		"the same number":           {numbered(5, 80, false), 7, false, true},
		"a marked frame":            {numbered(6, 80, true), 7, false, true},
		"a marked one far away":     {numbered(86, 80, true), 7, false, false},
	} {
		stands := Position{Last: numbered(5, 80, false), Step: 7}

		assert.Equal(t, test.inRow, stands.Settle(test.header), name)
		assert.Equal(t, test.step, stands.Step, name)
		assert.Equal(t, test.settled, stands.Settled, name)
	}
}

// TestStandAfter checks that the frame after the one given lacks nothing before it, whatever came before.
func TestStandAfter(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 1, Settled: true}

	stands.Miss(numbered(3, 80, false))
	stands.StandAfter(numbered(9, 80, false), 80)
	assert.Equal(t, int64(800), stands.Next)
	assert.Zero(t, stands.Finish())

	stands.StandAfter(numbered(9, 80, false), 80)
	assert.Zero(t, stands.Pass(numbered(10, 80, false), 0, 100))
}

// TestStepBack checks when a frame that goes back starts another stream. It does so after the limit, or with the number 0
// while nothing has shown the limit to be the end. Any other one is a repeat, which leaves the step as it is.
func TestStepBack(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		number, end int64
		surveyed    bool
		want        Position
	}{
		"a repeat":             {3, 500, false, Position{Step: 80, Settled: true}},
		"after the limit":      {3, 900, false, Position{Step: 80, Followed: true}},
		"0 before the limit":   {0, 500, false, Position{Step: 20, Followed: true}},
		"0 before a sure end":  {0, 500, true, Position{Step: 80, Settled: true}},
		"0 after the sure end": {0, 900, true, Position{Step: 20, Followed: true}},
	} {
		stands := Position{Limit: Place{Offset: 900, Sample: 800}, Found: 80, proven: true, Surveyed: test.surveyed}

		stands.StandAfter(numbered(5, 80, false), 80)
		stands.Miss(numbered(7, 80, false))
		assert.Equal(t, int64(2*80), stands.StepBack(numbered(test.number, 20, false), test.end), name)

		assert.True(t, stands.Broken, name)
		assert.Zero(t, stands.Last, name)
		assert.Equal(t, int64(8*80), stands.Next, name)
		assert.Equal(t, test.want.Step, stands.Step, name)
		assert.Equal(t, test.want.Settled, stands.Settled, name)
		assert.Equal(t, test.want.Followed, stands.Followed, name)
	}
}
