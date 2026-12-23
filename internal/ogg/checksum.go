// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"encoding/binary"
	"hash/crc32"
	"math/bits"
)

const (
	// wordSize is the size of a word in bytes.
	wordSize = 8
	// mirrorSize is the number of bytes that are mirrored at a time.
	mirrorSize = 128 * wordSize
)

// checksum computes the checksum of a page, as if the field that holds it were 0.
//
// The checksum takes the most significant bit of each byte first and starts at 0. The one in the standard
// library has the same polynomial but takes the least significant bit first. It gives the same remainder,
// with its bits in reverse, when the bits of each byte are reversed too.
//
// Parameters:
//   - page: the page, at least its header.
//   - mirror: where the reversed bytes go.
//
// Returns:
//   - uint32: the checksum.
func checksum(page []byte, mirror *[mirrorSize]byte) uint32 {
	// The library inverts the remainder before and after each update.
	crc := ^uint32(0)

	for at := 0; at < len(page); at += mirrorSize {
		mirrored := mirror[:min(len(page)-at, mirrorSize)]

		reverseBits(mirrored, page[at:])

		if at == 0 {
			clear(mirrored[checksumAt:segmentsAt])
		}

		crc = crc32.Update(crc, crc32.IEEETable, mirrored)
	}

	return bits.Reverse32(^crc)
}

// reverseBits reverses the bits of each byte.
//
// Parameters:
//   - reversed: where the bytes go.
//   - data: the bytes, at least as many.
func reverseBits(reversed, data []byte) {
	for len(reversed) >= wordSize {
		word := bits.Reverse64(binary.LittleEndian.Uint64(data))

		binary.BigEndian.PutUint64(reversed, word)

		reversed, data = reversed[wordSize:], data[wordSize:]
	}

	for at := range reversed {
		reversed[at] = bits.Reverse8(data[at])
	}
}
