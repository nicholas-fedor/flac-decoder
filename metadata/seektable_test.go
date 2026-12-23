// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestParseSeekTable checks that the points are kept in order, and that placeholders, impossible
// points and a partial point are left out.
func TestParseSeekTable(t *testing.T) {
	t.Parallel()

	body := slices.Concat(
		flactest.SeekPoint{Sample: 0, Offset: 0, BlockSize: 4096}.Bytes(),
		flactest.SeekPoint{Sample: 1 << 63, Offset: 1, BlockSize: 1}.Bytes(),
		flactest.SeekPoint{Sample: 1, Offset: 1 << 63, BlockSize: 1}.Bytes(),
		flactest.SeekPoint{Sample: 1<<36 - 1, Offset: 1 << 40, BlockSize: 65535}.Bytes(),
		flactest.SeekPoint{Sample: 8192, Offset: 100, BlockSize: 16}.Bytes(),
		flactest.SeekPoint{Sample: flactest.Placeholder}.Bytes(),
		flactest.SeekPoint{Sample: 9, Offset: 9, BlockSize: 9}.Bytes()[:17],
	)

	assert.Equal(t, []SeekPoint{
		{Sample: 0, Offset: 0, BlockSize: 4096},
		{Sample: 1<<36 - 1, Offset: 1 << 40, BlockSize: 65535},
		{Sample: 8192, Offset: 100, BlockSize: 16},
	}, ParseSeekTable(body))
}

// TestParseSeekTableEmpty checks that a table without points is not nil.
func TestParseSeekTableEmpty(t *testing.T) {
	t.Parallel()

	points := ParseSeekTable(nil)

	assert.NotNil(t, points)
	assert.Empty(t, points)
}
