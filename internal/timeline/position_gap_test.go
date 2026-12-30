// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// TestGap checks how many samples a frame lacks before it, also while what the numbers count is a guess.
func TestGap(t *testing.T) {
	t.Parallel()

	// Each case has the guess, whether it is settled, the number of the frame after frame 0 and the gap.
	for name, tt := range map[string]struct {
		step    Numbering
		settled bool
		number  int64
		want    int64
	}{
		"the next frame":        {20, true, 1, 0},
		"two frames gone":       {20, true, 3, 40},
		"the number goes back":  {20, true, 0, -20},
		"a wrong guess":         {1, false, 1, 0},
		"a guess, a low number": {1, false, 3, -17},
		"a guess, going back":   {1, false, 0, -20},
		"sample numbers":        {1, true, 20, 0},
		"a guess of the frames": {20, false, 20, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Last: numbered(0, 20, false), Next: 20, Step: tt.step, Settled: tt.settled}
			before := stands

			assert.Equal(t, tt.want, stands.Gap(numbered(tt.number, 20, false)))
			assert.Equal(t, before, stands)
		})
	}
}

// TestPassBroken checks which numbers do not fit to those before them. Damaged frames leave their bytes in the file, and
// half as many as the frames had are enough. One frame can be gone without a trace. Numbers that fit give silence for the
// whole gap.
func TestPassBroken(t *testing.T) {
	t.Parallel()

	// lost is the number of bytes in the gap, and silent is the number of samples that it gives. want reports whether
	// the number does not fit.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Step: 80, Settled: true}
			stands.MoveTo(5 * 80)
			stands.Pass(numbered(5, 80, false), 0, 0)
			require.False(t, stands.Broken)

			assert.Equal(t, test.silent, stands.Pass(numbered(test.number, 80, false), test.lost, 100))
			assert.Equal(t, test.want, stands.Broken)

			stands.Pass(numbered(test.number+1, 80, false), 0, 100)
			assert.Equal(t, test.want, stands.Broken, "one frame later")

			stands.MoveTo(0)
			assert.False(t, stands.Broken, "after a move")
		})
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

// TestMaxSilence checks which of the two limits of a silence holds, and which block size counts.
func TestMaxSilence(t *testing.T) {
	t.Parallel()

	noRate := numbered(0, 4096, false)
	noRate.SampleRate = 0

	slow := numbered(0, 65535, false)
	slow.SampleRate = 8000

	// last is the frame before the gap, and want is the limit in samples.
	tests := []struct {
		name         string
		step         Numbering
		last, header frame.Header
		want         int64
	}{
		{"blocks", 1, numbered(0, 4096, false), numbered(1, 16, false), 50 * 4096},
		{"seconds", 1, numbered(0, 16384, false), numbered(1, 16, false), 5 * 44100},
		{"no sample rate", 1, noRate, noRate, 50 * 4096},
		{"a block longer than that", 1, slow, slow, 65535},
		{"no frame before", 1, numbered(0, 0, false), numbered(1, 16, false), 50 * 16},
		{"a short last block", 4096, numbered(0, 0, false), numbered(1, 16, false), 50 * 4096},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Last: tt.last, Step: tt.step, Settled: true}
			assert.Equal(t, tt.want, stands.maxSilence(tt.header))
		})
	}
}

// TestPositionMiss checks which damaged frames give silence at the end. Any number of them in a row give it for all of
// their samples. One that starts before the next sample or too far after the others gives none.
func TestPositionMiss(t *testing.T) {
	t.Parallel()

	// Each case has a number of damaged frames in a row after a whole one, and then another damaged one.
	for name, test := range map[string]struct {
		inRow int64
		then  frame.Header
		want  int64
	}{
		"the next frame":                        {0, numbered(5, 80, false), 80},
		"a later frame":                         {0, numbered(7, 80, false), 3 * 80},
		"the last within reach":                 {0, numbered(55, 80, false), 51 * 80},
		"a short one there":                     {0, numbered(55, 16, false), 50*80 + 16},
		"one beyond that":                       {0, numbered(56, 80, false), 0},
		"an earlier frame":                      {0, numbered(4, 80, false), 0},
		"after a row, the last within reach":    {200, numbered(255, 80, false), 251 * 80},
		"after a row, one beyond that":          {200, numbered(256, 80, false), 200 * 80},
		"after a row, a lower number":           {200, numbered(150, 80, false), 200 * 80},
		"after a row, a block longer than that": {200, numbered(205, 52*80, false), 200 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: 80, Last: numbered(4, 80, false), Next: 5 * 80, Step: 80}

			for number := range test.inRow {
				stands.Miss(numbered(5+number, 80, false), 0)
			}

			stands.Miss(test.then, 0)
			assert.Equal(t, test.want, stands.Finish())
			assert.Equal(t, 5*80+test.want, stands.Next)
			assert.Zero(t, stands.Finish())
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
		stands.Miss(numbered(5, 80, false), 0)
		assert.Equal(t, want, stands.Finish(), "a length of %d", total)

		stands.StandAfter(numbered(4, 80, false), 80)
		stands.Miss(numbered(5, 80, false), 0)
		assert.Equal(t, int64(51*80), stands.Pass(numbered(105, 80, false), 0, 100), "a length of %d", total)
	}
}
