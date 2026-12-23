// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCueSheetBytes checks the size of a cue sheet and where the fields around its reserved bytes
// land.
func TestCueSheetBytes(t *testing.T) {
	t.Parallel()

	sheet := CueSheet{
		Catalog: "123", LeadIn: 0x102, Flags: CueCD,
		Tracks: []CueTrack{
			{Offset: 3, Number: 1, ISRC: "ABC", Flags: CuePreEmphasis, Indexes: []CueIndex{{Offset: 4, Number: 1}}},
			{Offset: 5, Number: 170},
		},
	}

	body := sheet.Bytes()

	require.Len(t, body, 396+36+12+36)
	assert.Equal(t, []byte{'1', '2', '3', 0}, body[:4])
	assert.Equal(t, []byte{1, 2, CueCD, 0}, body[134:138])
	assert.Equal(t, []byte{0, 2}, body[394:396])

	track := body[396:]

	assert.Equal(t, []byte{3, 1, 'A', 'B', 'C', 0}, track[7:13])
	assert.Equal(t, []byte{CuePreEmphasis, 0}, track[21:23])
	assert.Equal(t, []byte{0, 1}, track[34:36])
	assert.Equal(t, []byte{4, 1, 0, 0, 0}, track[43:48])
	assert.Equal(t, []byte{5, 170}, track[55:57])
}
