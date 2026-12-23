// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// checkInput is the input that the published check values of CRC algorithms are computed from.
const checkInput = "123456789"

// TestCRC checks both CRCs against the published check values of their parameters.
func TestCRC(t *testing.T) {
	t.Parallel()

	assert.Equal(t, byte(0xf4), crc8([]byte(checkInput)))
	assert.Equal(t, uint16(0xfee8), updateCRC16(0, []byte(checkInput)))
}

// TestUpdateCRC16 checks that adding bytes in parts gives the CRC-16 of the whole.
func TestUpdateCRC16(t *testing.T) {
	t.Parallel()

	whole := updateCRC16(0, []byte(checkInput))

	for at := range checkInput {
		assert.Equal(t, whole, updateCRC16(updateCRC16(0, []byte(checkInput[:at])), []byte(checkInput[at:])))
	}
}

// TestCheckCRC covers a whole frame, a damaged one, one cut short and bytes too few for a CRC-16.
func TestCheckCRC(t *testing.T) {
	t.Parallel()

	whole := cdHead.Frame([]byte{1, 2, 3, 4})

	assert.True(t, CheckCRC(whole))
	assert.False(t, CheckCRC(whole[:len(whole)-1]))
	assert.False(t, CheckCRC([]byte{0, 0}))
	assert.False(t, CheckCRC(nil))

	for at := range whole {
		damaged := cdHead.Frame([]byte{1, 2, 3, 4})
		damaged[at] ^= 0x10

		assert.False(t, CheckCRC(damaged), "byte %d", at)
	}
}
