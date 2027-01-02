// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

// CRC parameters and the size of a byte.
const (
	// crc8Width is the width of the CRC-8 in bits.
	crc8Width = 8
	// crc8Polynomial is the polynomial of the CRC-8, without its top term.
	crc8Polynomial = 0x07
	// crc16Width is the width of the CRC-16 in bits.
	crc16Width = 16
	// crc16Polynomial is the polynomial of the CRC-16, without its top term.
	crc16Polynomial = 0x8005
	// crc32Width is the width of the CRC-32 in bits.
	crc32Width = 32
	// crc32Polynomial is the polynomial of the CRC-32, without its top term.
	crc32Polynomial = 0x04c11db7
	// byteBits is the number of bits in a byte.
	byteBits = 8
	// byteMask masks the lowest byte of a number.
	byteMask = 0xff
)

// CRC8 computes the CRC-8 that ends a frame header.
//
// Parameters:
//   - data: the header's bytes before the CRC-8.
//
// Returns:
//   - byte: the CRC-8.
func CRC8(data []byte) byte {
	return byte(divide(data, crc8Width, crc8Polynomial)) //nolint:gosec // The remainder has 8 bits.
}

// CRC16 computes the CRC-16 that ends a frame.
//
// Parameters:
//   - data: the frame's bytes before the CRC-16.
//
// Returns:
//   - uint16: the CRC-16.
func CRC16(data []byte) uint16 {
	return uint16(divide(data, crc16Width, crc16Polynomial)) //nolint:gosec // The remainder has 16 bits.
}

// CRC32 computes the CRC-32 of an Ogg page.
//
// Parameters:
//   - data: the page, with 0 in the field that holds the CRC-32.
//
// Returns:
//   - uint32: the CRC-32.
func CRC32(data []byte) uint32 {
	return divide(data, crc32Width, crc32Polynomial)
}

// divide computes the remainder of data by a polynomial, one bit at a time.
//
// Parameters:
//   - data: the bytes, most significant bit first.
//   - width: the width of the remainder in bits.
//   - polynomial: the polynomial, without its top term.
//
// Returns:
//   - uint32: the remainder.
func divide(data []byte, width int, polynomial uint32) uint32 {
	var remainder uint32

	for at := range len(data) * byteBits {
		bit := uint32(data[at/byteBits]>>(byteBits-1-at%byteBits)) & 1
		top := remainder >> (width - 1) & 1

		remainder = remainder << 1 & (1<<width - 1)
		if top != bit {
			remainder ^= polynomial
		}
	}

	return remainder
}
