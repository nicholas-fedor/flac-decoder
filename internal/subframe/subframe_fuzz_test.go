// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// FuzzDecode checks that any bytes decode or fail alike whether they are all at hand or arrive one
// by one.
//
// The seed corpus holds subframes with random contents.
func FuzzDecode(f *testing.F) {
	for seed := range uint64(20) {
		built := randomSubframe(rand.New(rand.NewPCG(seed, 2)))
		f.Add(flactest.Audio(built), uint16(len(built.Samples)), uint8(built.BitDepth))
	}

	f.Fuzz(func(t *testing.T, data []byte, size uint16, depth uint8) {
		bitDepth := int(depth)%33 + 1
		samples, offset, err := decodeBytes(data, len(data), int(size)+1, bitDepth)
		again, offsetAgain, errAgain := decodeBytes(data, 1, int(size)+1, bitDepth)

		require.Equal(t, err, errAgain)

		if err != nil {
			return
		}

		assert.Equal(t, samples, again)
		assert.Equal(t, offset, offsetAgain)
		assert.LessOrEqual(t, offset, len(data))
	})
}

// FuzzRoundTrip checks that a subframe decodes to the samples it was built from.
//
// The seed corpus holds one seed. TestRandomSubframes covers thousands.
func FuzzRoundTrip(f *testing.F) {
	f.Add(uint64(0), uint64(3))

	f.Fuzz(func(t *testing.T, high, low uint64) {
		built := randomSubframe(rand.New(rand.NewPCG(high, low)))

		data := flactest.Audio(built)

		samples, _, err := decodeBytes(data, len(data), len(built.Samples), built.BitDepth)
		require.NoError(t, err)
		assert.Equal(t, built.Samples, samples)
	})
}
