// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package block

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestStereo checks that each way to store two channels gives them back, at every bit depth.
//
// The samples are noise, so the side channel uses all of its bits.
func TestStereo(t *testing.T) {
	t.Parallel()

	for _, layout := range []byte{flactest.Stereo, flactest.LeftSide, flactest.SideRight, flactest.MidSide} {
		for bitDepth := 4; bitDepth <= 32; bitDepth++ {
			t.Run(fmt.Sprintf("layout %d at %d bits", layout, bitDepth), func(t *testing.T) {
				t.Parallel()

				made := flactest.Noise(uint64(bitDepth), 2, 500, bitDepth).Stored(layout)
				limit := int64(1) << (bitDepth - 1)

				// The widest differences.
				copy(made.Channels[0], []int64{limit - 1, -limit, limit - 1, -limit})
				copy(made.Channels[1], []int64{-limit, limit - 1, limit - 1, -limit})

				decoded, err := decodeBlock(t, made.Frame(0), bitDepth)
				require.NoError(t, err)
				assert.Equal(t, made.Channels, decoded.channels)
			})
		}
	}
}
