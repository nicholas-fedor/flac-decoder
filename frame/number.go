// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import "math/bits"

// The bytes of a coded number.
const (
	// singleByte is the lowest first byte that does not hold the whole number.
	singleByte = 0x80
	// leadInvalid is the first byte that starts no coded number.
	leadInvalid = 0xff
	// continuation is the top two bits of every byte after the first.
	continuation = 0x80
	// continuationMask masks the top two bits.
	continuationMask = 0xc0
	// continuationBits is the number of bits each byte after the first adds.
	continuationBits = 6
)

// parseNumber parses the coded number at the start of data.
//
// It is coded like UTF-8, in up to 7 bytes for a number of up to 36 bits.
//
// Parameters:
//   - data: the bytes from the coded number onward, of which there is at least one.
//
// Returns:
//   - int64: the number.
//   - int: the size of the coded number in bytes.
//   - error: [ErrNoHeader] when data starts with no coded number, or [ErrShortHeader] when it ends
//     before the coded number does.
func parseNumber(data []byte) (int64, int, error) {
	lead := data[0]
	if lead < singleByte {
		return int64(lead), 1, nil
	}

	// The first byte starts with a set bit for each byte of the number, then a clear bit.
	size := bits.LeadingZeros8(^lead)
	if size == 1 || lead == leadInvalid {
		return 0, 0, ErrNoHeader
	}

	number := int64(lead & (leadInvalid >> size))

	for _, part := range data[1:min(size, len(data))] {
		if part&continuationMask != continuation {
			return 0, 0, ErrNoHeader
		}

		number = number<<continuationBits | int64(part&^continuationMask)
	}

	if len(data) < size {
		return 0, 0, ErrShortHeader
	}

	return number, size, nil
}
