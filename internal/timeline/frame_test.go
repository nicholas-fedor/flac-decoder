// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFrameCounted checks that the index follows what the number counts, and that the offsets stay.
func TestFrameCounted(t *testing.T) {
	t.Parallel()

	found := Frame{Offset: 900, Sample: 7, Stream: 800, Header: numbered(7, 80, false)}

	for step, sample := range map[Numbering]int64{1: 7, 80: 560} {
		assert.Equal(t, Place{Offset: 900, Sample: sample, Stream: 800}, found.Counted(step))
	}
}
