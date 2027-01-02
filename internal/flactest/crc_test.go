// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// checkInput is the input that the published check values of CRC algorithms are computed from.
const checkInput = "123456789"

// TestCRC checks each CRC against the published check value of its parameters. The one of the CRC-32 is that of
// CRC-32/CKSUM, which inverts the result.
func TestCRC(t *testing.T) {
	t.Parallel()

	assert.Equal(t, byte(0xf4), CRC8([]byte(checkInput)))
	assert.Equal(t, uint16(0xfee8), CRC16([]byte(checkInput)))
	assert.Equal(t, ^uint32(0x765e7680), CRC32([]byte(checkInput)))
}
