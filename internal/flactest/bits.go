// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

// Bits builds bytes from numbers of any width, the most significant bit first.
type Bits struct {
	// bytes holds the bits written, with zeros after the last one.
	bytes []byte
	// count is the number of bits written.
	count int
}

// Bytes returns the bits as bytes.
//
// Returns:
//   - []byte: the bytes, where zeros pad the last one.
func (b *Bits) Bytes() []byte {
	return b.bytes
}

// Rice writes a number as a Rice code.
//
// Parameters:
//   - number: the number.
//   - parameter: the number of bits after the code's one.
func (b *Bits) Rice(number int64, parameter int) {
	// The lowest bit is the sign. Above it, a negative number counts from -1 down.
	magnitude, sign := number, uint64(0)
	if number < 0 {
		magnitude, sign = -(number + 1), 1
	}

	folded := uint64(magnitude)<<1 | sign //nolint:gosec // The magnitude is not negative.

	b.Unary(int(folded >> parameter)) //nolint:gosec // A test's residual has few bits.
	b.Unsigned(folded, parameter)
}

// Signed writes a number as two's complement.
//
// Parameters:
//   - number: the number.
//   - width: the number of bits.
func (b *Bits) Signed(number int64, width int) {
	b.Unsigned(uint64(number), width) //nolint:gosec // The low bits are the two's complement.
}

// Unary writes a number as that many zeros and a one.
//
// Parameters:
//   - number: the number.
func (b *Bits) Unary(number int) {
	for range number {
		b.write(0)
	}

	b.write(1)
}

// Unsigned writes the low bits of a number.
//
// Parameters:
//   - number: the number.
//   - width: the number of bits.
func (b *Bits) Unsigned(number uint64, width int) {
	for at := width - 1; at >= 0; at-- {
		b.write(byte(number >> at & 1))
	}
}

// write adds a bit.
//
// Parameters:
//   - bit: the bit, 0 or 1.
func (b *Bits) write(bit byte) {
	place := b.count % byteBits
	if place == 0 {
		b.bytes = append(b.bytes, 0)
	}

	b.bytes[len(b.bytes)-1] |= bit << (byteBits - 1 - place)
	b.count++
}
