// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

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

// updateCRC16 adds bytes to a CRC-16.
//
// Parameters:
//   - crc: the CRC-16 of the bytes before data, or 0 when there are none.
//   - data: the bytes to add.
//
// Returns:
//   - uint16: the CRC-16 with data added.
func updateCRC16(crc uint16, data []byte) uint16 {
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
