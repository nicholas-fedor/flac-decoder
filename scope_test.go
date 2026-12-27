// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestBound checks that a block has only the samples of its own number when the numbers count frames, and all of its
// samples when they count samples.
func TestBound(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		step     numbering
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
		assert.Equal(t, tt.want, tt.step.bound(numbered(5, tt.size, tt.variable)), name)
	}
}

// TestScopeNeeds checks which samples a stream still needs a frame for. Silence stands for those before the first frame.
func TestScopeNeeds(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		total, sample int64
		want          bool
	}{
		"before the audio":   {900, 50, true},
		"in the silence":     {900, 100, false},
		"in the first frame": {900, 300, true},
		"the last sample":    {900, 899, true},
		"the end":            {900, 900, false},
		"an unknown length":  {0, 300, false},
	} {
		within := scope{start: place{sample: 100}, total: test.total}

		assert.Equal(t, test.want, within.needs(place{sample: 300}, test.sample), name)
	}
}
