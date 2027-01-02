// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"io"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAllowWork checks how much work searches can do. It is four times the size of the file and 16 MiB more. Work
// before that does not count, and the highest size that a file can give does not overflow the limit.
func TestAllowWork(t *testing.T) {
	t.Parallel()

	const before = 1000

	for size, most := range map[int64]int64{100 << 20: 4*100<<20 + 16<<20, math.MaxInt64: math.MaxInt64/2 - 3 + 16<<20} {
		input, err := NewFile(t.Context(), io.NewSectionReader(bytes.NewReader(nil), 0, size))
		require.NoError(t, err)

		input.Work.Done = before
		input.AllowWork()

		input.Work.Done += most - 1
		assert.False(t, input.Work.Spent(), "%+v", size)

		input.Work.Done++
		assert.True(t, input.Work.Spent(), "%+v", size)
	}
}

// TestWorkUnits checks that eight samples count as much as a byte.
func TestWorkUnits(t *testing.T) {
	t.Parallel()

	var made Work

	made.AddBytes(100)
	made.AddSamples(8 * 30)
	assert.Equal(t, int64(130), made.Done)
}
