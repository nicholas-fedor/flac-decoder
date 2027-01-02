// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNarrow checks that a search notes an index that does not fit between those of its two places.
func TestNarrow(t *testing.T) {
	t.Parallel()

	low, high := Place{Offset: 1000, Sample: 500}, Place{Offset: 9000, Sample: 4000}

	// found is the place that the search finds, and want reports whether its index does not fit.
	for name, test := range map[string]struct {
		found Place
		want  bool
	}{
		"the lowest":     {Place{Offset: 5000, Sample: 500}, false},
		"the highest":    {Place{Offset: 5000, Sample: 3999}, false},
		"one below":      {Place{Offset: 5000, Sample: 499}, true},
		"one above":      {Place{Offset: 5000, Sample: 4000}, true},
		"no whole frame": {Nowhere(), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			left := NewSearch(Part{Low: low, High: high}, 0)
			left.Narrow(2000, 4900, test.found)
			assert.Equal(t, test.want, left.Broken)

			left.Narrow(2000, 4950, left.Low)
			assert.Equal(t, test.want, left.Broken, "one probe later")
		})
	}
}

// TestSearchAim checks where probes look. They start before the estimate, go twice as far after two slow ones, and halve
// the bytes after a third.
func TestSearchAim(t *testing.T) {
	t.Parallel()

	const lead = 32 << 10

	left := NewSearch(Part{Low: Place{Offset: 0, Sample: 0}, High: Place{Offset: 100 * lead, Sample: 1000}}, 0)

	assert.Equal(t, int64(9*lead), left.Aim(100))

	for _, want := range []int64{9 * lead, 19 * lead, 49 * lead} {
		// The probe finds a frame right after the low place, so it rules out nothing.
		left.Narrow(100, 0, left.Low)
		assert.Equal(t, want, left.Aim(100))
	}

	left.Narrow(100, 50*lead, Place{Offset: 51 * lead, Sample: 500})
	assert.Equal(t, int64(9*lead), left.Aim(100), "a good probe starts over")
	assert.Negative(t, left.Aim(1))
}

// TestReach checks that a reach is at least 32 KiB, and three frames when those are larger.
func TestReach(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(32<<10), Reach(0))
	assert.Equal(t, int64(32<<10), Reach(10_000))
	assert.Equal(t, int64(60_000), Reach(20_000))
}
