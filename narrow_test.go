// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNarrow checks that a search notes an index that does not fit between those of its two places.
func TestNarrow(t *testing.T) {
	t.Parallel()

	low, high := place{offset: 1000, sample: 500}, place{offset: 9000, sample: 4000}

	for name, test := range map[string]struct {
		found place
		want  bool
	}{
		"the lowest":     {place{offset: 5000, sample: 500}, false},
		"the highest":    {place{offset: 5000, sample: 3999}, false},
		"one below":      {place{offset: 5000, sample: 499}, true},
		"one above":      {place{offset: 5000, sample: 4000}, true},
		"no whole frame": {place{offset: unknown, sample: unknown}, false},
	} {
		left := search{low: low, high: high}
		left.narrow(2000, 4900, test.found)
		assert.Equal(t, test.want, left.broken, name)

		left.narrow(2000, 4950, left.low)
		assert.Equal(t, test.want, left.broken, "%s, one probe later", name)
	}
}
