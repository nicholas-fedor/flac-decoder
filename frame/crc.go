// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"encoding/binary"
	"math/bits"
)

// CRC parameters.
//
// Both CRCs start at 0 and take the most significant bit of each byte first.
const (
	// crc8Polynomial is the polynomial x^8 + x^2 + x + 1, without its top term.
	crc8Polynomial = 0x07
	// crc8Width is the number of bits in a CRC-8.
	crc8Width = 8
	// crc16Polynomial is the polynomial x^16 + x^15 + x^2 + 1, without its top term.
	crc16Polynomial = 0x8005
	// crc16Width is the number of bits in a CRC-16.
	crc16Width = 16
	// crc16Size is the size in bytes of the CRC-16 that ends a frame.
	crc16Size = 2
)

// Sizes of the pieces that a CRC-16 is computed from.
const (
	// wordSize is the size of a word in bytes.
	wordSize = 8
	// foldWords is the number of words in a block that is folded.
	foldWords = 16
	// foldSize is the size of that block in bytes.
	foldSize = foldWords * wordSize
	// foldMiddle is how many places after a cleared word the second of the three words that it changes is.
	foldMiddle = 14
)

// crc8Table holds the CRC-8 of each byte value.
var crc8Table = makeCRCTable[uint8](crc8Polynomial, crc8Width)

// crc16Table holds the CRC-16 of each byte value.
var crc16Table = makeCRCTable[uint16](crc16Polynomial, crc16Width)

// CheckCRC reports whether the CRC-16 at the end of a frame matches the bytes before it.
//
// Parameters:
//   - frame: the whole frame, from the first byte of its header to the last byte of its CRC-16.
//
// Returns:
//   - bool: whether the CRC-16 matches.
func CheckCRC(frame []byte) bool {
	// The CRC-16 of bytes followed by their own CRC-16 is 0.
	return len(frame) > crc16Size && updateCRC16(0, frame) == 0
}

// crc8 computes the CRC-8 of a frame header.
//
// Parameters:
//   - data: the header's bytes before its CRC-8.
//
// Returns:
//   - byte: the CRC-8.
func crc8(data []byte) byte {
	var crc byte

	for _, value := range data {
		crc = crc8Table[crc^value]
	}

	return crc
}

// foldCRC16 replaces bytes with fewer bytes that have the same CRC-16.
//
// A CRC is the remainder of a division by its polynomial, so adding a multiple of the polynomial does
// not change it. The 64th power of this one is x^1024 + x^960 + x^128 + 1. Adding a multiple of that
// clears a word when it changes the words 1, 14 and 16 places after it in the same way.
//
// Parameters:
//   - folded: where the last whole block goes, with every word before it folded into it.
//   - crc: the CRC-16 of the bytes before data, or 0 when there are none.
//   - data: the bytes, at least one block.
//
// Returns:
//   - []byte: the bytes of data after the last whole block.
func foldCRC16(folded *[foldSize]byte, crc uint16, data []byte) []byte {
	// A CRC of earlier bytes counts as if it were added to the next two.
	previous := uint64(bits.ReverseBytes16(crc))

	// The 16 words before the current one, each at its place in its block.
	var words [foldWords]uint64

	for len(data) >= 2*foldSize {
		block := (*[foldSize]byte)(data)

		for at := range words {
			previous ^= binary.LittleEndian.Uint64(block[at*wordSize:]) ^
				words[(at+foldWords-foldMiddle)%foldWords] ^ words[at]

			words[at] = previous
		}

		data = data[foldSize:]
	}

	for at := range words {
		word := binary.LittleEndian.Uint64(data[at*wordSize:]) ^ previous ^
			words[(at+foldWords-foldMiddle)%foldWords] ^ words[at]

		binary.LittleEndian.PutUint64(folded[at*wordSize:], word)

		// The words of the last block stay, so they change none after them.
		previous, words[at] = 0, 0
	}

	return data[foldSize:]
}

// updateCRC16 adds bytes to a CRC-16.
//
// Parameters:
//   - crc: the CRC-16 of the bytes before data, or 0 when there are none.
//   - data: the bytes to add.
//
// Returns:
//   - uint16: the CRC-16 with data added.
func updateCRC16(crc uint16, data []byte) uint16 {
	// Below two blocks, folding saves nothing.
	if len(data) >= 2*foldSize {
		var folded [foldSize]byte

		data = foldCRC16(&folded, crc, data)
		crc = updateCRC16(0, folded[:])
	}

	for _, value := range data {
		crc = crc<<byteBits ^ crc16Table[byte(crc>>byteBits)^value]
	}

	return crc
}

// makeCRCTable computes the CRC of each byte value.
//
// Parameters:
//   - polynomial: the polynomial without its top term.
//   - width: the number of bits in the CRC.
//
// Returns:
//   - [256]T: the CRC values.
func makeCRCTable[T uint8 | uint16](polynomial T, width int) [256]T {
	var table [256]T

	for value := range table {
		crc := T(value) << (width - byteBits)

		for range byteBits {
			top := crc >> (width - 1)

			crc <<= 1
			if top != 0 {
				crc ^= polynomial
			}
		}

		table[value] = crc
	}

	return table
}
