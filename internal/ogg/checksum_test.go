// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestChecksum compares the checksum with that of a division of one bit at a time. The sizes leave every number of
// bytes after the last whole word, and lie around the number of bytes that are reversed at a time. What the field of
// the checksum holds must not count.
func TestChecksum(t *testing.T) {
	t.Parallel()

	var mirror [mirrorSize]byte

	for _, size := range []int{
		headerSize, 28, 29, 30, 31, 32, 33, 34, 35, mirrorSize - 1, mirrorSize, mirrorSize + 1, 2*mirrorSize + 13, maxPageSize,
	} {
		page := make([]byte, size)
		for at := range page {
			page[at] = byte(at*7/5 + 1)
		}

		empty := slices.Clone(page)
		clear(empty[checksumAt:segmentsAt])

		assert.Equal(t, flactest.CRC32(empty), checksum(page, &mirror), "size %d", size)
	}
}
