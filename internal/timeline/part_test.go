// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestPartHolds checks that a part holds the frame at its start and none at its end.
func TestPartHolds(t *testing.T) {
	t.Parallel()

	within := Part{Low: Place{Offset: 100}, High: Place{Offset: 200}}

	for offset, want := range map[int64]bool{99: false, 100: true, 199: true, 200: false, Unknown: false} {
		assert.Equal(t, want, within.Holds(Place{Offset: offset}), "offset %d", offset)
	}
}
