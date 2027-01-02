// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"encoding/binary"
	"math"
)

// fields reads the fields of a block's body in order.
//
// Once a field is malformed, that field and every one after it read as zero.
type fields struct {
	// rest holds the bytes of the body not yet read.
	rest []byte
	// malformed reports whether the body ended before a field did or held a value out of range.
	malformed bool
}

// Sizes of integer fields in bytes.
const (
	// size8 is the size of an 8-bit field.
	size8 = 1
	// size32 is the size of a 32-bit field.
	size32 = 4
	// size64 is the size of a 64-bit field.
	size64 = 8
)

// bytes reads a field of a given size.
//
// Parameters:
//   - size: the size in bytes.
//
// Returns:
//   - []byte: the field, which shares the body's memory, or nil when it is malformed.
func (f *fields) bytes(size uint32) []byte {
	if f.malformed || uint64(size) > uint64(len(f.rest)) {
		f.malformed = true

		return nil
	}

	field := f.rest[:size:size]

	f.rest = f.rest[size:]

	return field
}

// littleUint32 reads a 32-bit unsigned integer, least significant byte first.
//
// Returns:
//   - uint32: the integer.
func (f *fields) littleUint32() uint32 {
	field := f.bytes(size32)
	if f.malformed {
		return 0
	}

	return binary.LittleEndian.Uint32(field)
}

// samples reads a 64-bit number of samples, most significant byte first.
//
// A number above the largest int64 is malformed, since no stream is that long.
//
// Returns:
//   - int64: the number of samples.
func (f *fields) samples() int64 {
	field := f.bytes(size64)
	if f.malformed {
		return 0
	}

	value := binary.BigEndian.Uint64(field)
	if value > math.MaxInt64 {
		f.malformed = true

		return 0
	}

	return int64(value)
}

// uint32 reads a 32-bit unsigned integer, most significant byte first.
//
// Returns:
//   - uint32: the integer.
func (f *fields) uint32() uint32 {
	field := f.bytes(size32)
	if f.malformed {
		return 0
	}

	return binary.BigEndian.Uint32(field)
}

// uint8 reads an 8-bit unsigned integer.
//
// Returns:
//   - uint8: the integer.
func (f *fields) uint8() uint8 {
	field := f.bytes(size8)
	if f.malformed {
		return 0
	}

	return field[0]
}
