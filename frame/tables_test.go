// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestBlockSizes checks the common block sizes against the formulas of the format.
func TestBlockSizes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, code{192, 0}, blockSizes[1])

	for bits := 2; bits <= 5; bits++ {
		assert.Equal(t, code{144 << bits, 0}, blockSizes[bits], "bits %d", bits)
	}

	for bits := 8; bits <= 15; bits++ {
		assert.Equal(t, code{1 << bits, 0}, blockSizes[bits], "bits %d", bits)
	}
}
