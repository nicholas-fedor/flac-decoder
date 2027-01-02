// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestPlaceEstimate checks that an estimate stays between the two places.
func TestPlaceEstimate(t *testing.T) {
	t.Parallel()

	low, high := Place{Offset: 1000, Sample: 100}, Place{Offset: 3000, Sample: 200}

	for sample, want := range map[int64]int64{0: 1000, 100: 1000, 150: 2000, 175: 2500, 200: 3000, 900: 3000} {
		assert.Equal(t, want, low.Estimate(high, sample), "%+v", sample)
	}
}

// TestPlaceDensity checks the samples for each byte of the file between two places.
func TestPlaceDensity(t *testing.T) {
	t.Parallel()

	assert.InDelta(t, 2.5, Place{Offset: 300, Sample: 900}.Density(Place{Offset: 100, Sample: 400}), 0)
}

// TestPlaceSince checks that the bytes between two places are those of the FLAC stream, not those of the file.
func TestPlaceSince(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(30), Place{Offset: 900, Stream: 50}.Since(Place{Offset: 100, Stream: 20}))
}
