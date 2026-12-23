// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// checkInput is the input that the published check values of CRC algorithms are computed from.
const checkInput = "123456789"

// TestCRC checks both CRCs against the published check values of their parameters.
func TestCRC(t *testing.T) {
	t.Parallel()

	assert.Equal(t, byte(0xf4), CRC8([]byte(checkInput)))
	assert.Equal(t, uint16(0xfee8), CRC16([]byte(checkInput)))
}
