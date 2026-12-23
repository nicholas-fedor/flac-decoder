// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// disc is the cue sheet of a CD with an audio track, a data track and a lead-out.
var disc = flactest.CueSheet{
	Catalog: "1234567890123", LeadIn: 88200, Flags: flactest.CueCD,
	Tracks: []flactest.CueTrack{
		{
			Offset: 0, Number: 1, ISRC: "ABCDE1234567", Flags: flactest.CuePreEmphasis,
			Indexes: []flactest.CueIndex{{Offset: 0, Number: 0}, {Offset: 588, Number: 1}},
		},
		{Offset: 1176, Number: 2, Flags: flactest.CueData, Indexes: []flactest.CueIndex{{Offset: 0, Number: 1}}},
		{Offset: 2352, Number: 170},
	},
}

// TestParseCueSheet covers a CD, and a cue sheet with the most text and none of the flags.
func TestParseCueSheet(t *testing.T) {
	t.Parallel()

	sheet, err := ParseCueSheet(append(disc.Bytes(), 1, 2, 3))

	require.NoError(t, err)
	assert.Equal(t, CueSheet{
		Catalog: "1234567890123", LeadIn: 88200, CD: true,
		Tracks: []CueTrack{
			{Offset: 0, Number: 1, ISRC: "ABCDE1234567", PreEmphasis: true, Indexes: []CueIndex{{0, 0}, {588, 1}}},
			{Offset: 1176, Number: 2, Data: true, Indexes: []CueIndex{{0, 1}}},
			{Offset: 2352, Number: 170},
		},
	}, sheet)

	catalog := strings.Repeat("9", 128)

	sheet, err = ParseCueSheet(flactest.CueSheet{Catalog: catalog, Tracks: []flactest.CueTrack{{Number: 255}}}.Bytes())

	require.NoError(t, err)
	assert.Equal(t, CueSheet{Catalog: catalog, Tracks: []CueTrack{{Number: 255}}}, sheet)
}

// TestParseCueSheetMalformed checks that every cut of a cue sheet is malformed. So is an offset that
// no stream reaches, and a cue sheet without tracks.
func TestParseCueSheetMalformed(t *testing.T) {
	t.Parallel()

	whole := disc.Bytes()

	for cut := range whole {
		sheet, err := ParseCueSheet(whole[:cut])

		require.ErrorIs(t, err, ErrMalformed, "cut to %d bytes", cut)
		assert.Zero(t, sheet)
	}

	far := slices.Clone(whole)
	far[396] = 0x80

	_, err := ParseCueSheet(far)
	require.ErrorIs(t, err, ErrMalformed)

	sheet, err := ParseCueSheet(flactest.CueSheet{Catalog: "123"}.Bytes())
	require.ErrorIs(t, err, ErrMalformed)
	assert.Zero(t, sheet)
}
