// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// TestAccounts checks how many bytes the missing frames need. Half of what they mostly take is enough, and one frame
// needs none. A frame is as long as the step, or as its block when the numbers count samples.
func TestAccounts(t *testing.T) {
	t.Parallel()

	// missing is the number of samples in the gap, and lost is the number of bytes in it.
	for name, test := range map[string]struct {
		step          Numbering
		missing, lost int64
		want          bool
	}{
		"none":                 {80, 0, 0, true},
		"one frame":            {80, 80, 0, true},
		"two frames":           {80, 160, 49, false},
		"two, with half of it": {80, 160, 50, true},
		"two of 160 samples":   {1, 320, 49, false},
		"one of 160 samples":   {1, 160, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.step.Accounts(numbered(5, 160, false), test.missing, test.lost, 100))
		})
	}
}

// TestBound checks that a block has only the samples of its own number when the numbers count frames, and all of its
// samples when they count samples.
func TestBound(t *testing.T) {
	t.Parallel()

	// want is the sample after the last one that the block has.
	for name, tt := range map[string]struct {
		step     Numbering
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.step.Bound(numbered(5, tt.size, tt.variable)))
		})
	}
}

// TestCountsFrames checks which numbers count frames. No frame number has more than 31 bits.
func TestCountsFrames(t *testing.T) {
	t.Parallel()

	// Each case has what the numbers count, the header of a frame, and whether its number counts frames.
	for name, test := range map[string]struct {
		step   Numbering
		header frame.Header
		want   bool
	}{
		"the first frame":      {80, numbered(0, 80, false), true},
		"a later one":          {80, numbered(5, 80, false), true},
		"the highest number":   {80, numbered(1<<31-1, 80, false), true},
		"a higher one":         {80, numbered(1<<31, 80, false), false},
		"a marked frame":       {80, numbered(0, 80, true), false},
		"a step of one sample": {1, numbered(5, 80, false), false},
		"a step still unknown": {0, numbered(5, 80, false), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.step.CountsFrames(test.header))
		})
	}
}

// TestRestarts checks which frames are not above the one before them, by their numbers or by their samples.
func TestRestarts(t *testing.T) {
	t.Parallel()

	// Each number counts 80 samples, so frame 5 starts at sample 400.
	for name, test := range map[string]struct {
		before, header frame.Header
		want           bool
	}{
		"no frame before":          {frame.Header{}, numbered(0, 80, false), false},
		"the next number":          {numbered(5, 80, false), numbered(6, 80, false), false},
		"the same number":          {numbered(5, 80, false), numbered(5, 80, false), true},
		"a sample after a frame":   {numbered(5, 80, false), numbered(401, 80, true), false},
		"the sample of that frame": {numbered(5, 80, false), numbered(400, 80, true), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, Numbering(80).Restarts(test.before, test.header))
		})
	}
}

// TestRevised checks what two headers in a row show about their numbers.
func TestRevised(t *testing.T) {
	t.Parallel()

	// step is what the numbers count before the second header is known, and want is what they count after that.
	for name, test := range map[string]struct {
		before, header frame.Header
		step, want     Numbering
	}{
		"frames, as before":            {numbered(5, 80, false), numbered(6, 80, false), 80, 80},
		"frames in the first blocks":   {numbered(5, 80, false), numbered(6, 80, false), 160, 160},
		"frames after sample numbers":  {numbered(5, 80, false), numbered(6, 80, false), 1, 80},
		"samples after frame numbers":  {numbered(400, 80, false), numbered(480, 80, false), 80, 1},
		"nothing where one is missing": {numbered(5, 80, false), numbered(7, 80, false), 1, 1},
		"nothing with a marked one":    {numbered(400, 80, false), numbered(480, 80, true), 80, 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.step.Revised(test.before, test.header))
		})
	}
}
