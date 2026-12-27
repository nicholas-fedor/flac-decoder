// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package bits

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

// Source gives the bytes that follow a window.
type Source interface {
	// More returns a longer window that starts at the same byte as the one before it.
	//
	// Returns:
	//   - []byte: the window.
	//   - error: why there is no longer window, or nil.
	More() ([]byte, error)
}

// Reader reads numbers from the bits of a frame.
type Reader struct {
	// source gives a longer window.
	source Source
	// err is the first error, or nil.
	err error
	// window holds the bytes from the start of the frame.
	window []byte
	// at is the number of bits read.
	at int
}

// The word that a read takes its bits from.
const (
	// wordBits is the number of bits in a word.
	wordBits = 64
	// wordSize is the size of a word in bytes.
	wordSize = 8
	// byteShift turns a number of bits into a number of bytes.
	byteShift = 3
	// bitMask masks the number of bits read from a byte.
	bitMask = 1<<byteShift - 1
	// wordMask masks a shift of a word, which spares the check for a longer one.
	wordMask = wordBits - 1
	// maxWidth is the number of bits a word is sure to hold after the bits read from its first byte.
	maxWidth = wordBits - bitMask
	// residualBits is the most bits in a Rice code's number.
	residualBits = 32
)

// ErrOverflow means that a Rice code holds a number of more than 32 bits.
var ErrOverflow = errors.New("residual sample over 32 bits")

// Align moves to the next byte boundary, past the bits that pad the last byte.
func (r *Reader) Align() {
	r.at = (r.at + bitMask) &^ bitMask
}

// Consumed returns the bytes of the frame up to the one that the next bit is in. The reader must not have an error.
//
// Returns:
//   - []byte: the bytes, from the start of the frame. They stay valid only until the next read.
func (r *Reader) Consumed() []byte {
	return r.window[:r.Offset()]
}

// Err returns the first error.
//
// Returns:
//   - error: [ErrOverflow], the source's error, or nil.
func (r *Reader) Err() error {
	return r.err
}

// Offset returns the offset in the frame of the byte that the next bit is in.
//
// Returns:
//   - int: the offset.
func (r *Reader) Offset() int {
	return r.at >> byteShift
}

// Reset starts reading a frame.
//
// Parameters:
//   - window: the bytes from the start of the frame, as many as are at hand.
//   - offset: the offset in the frame of the first byte to read.
//   - source: gives more bytes when the window runs out.
func (r *Reader) Reset(window []byte, offset int, source Source) {
	*r = Reader{source: source, err: nil, window: window, at: offset << byteShift}
}

// Rice reads a run of Rice codes.
//
// A code is a number of zeros, a one, and as many bits as the parameter says. The zeros count the
// upper part of the number. The number's lowest bit is its sign.
//
// Parameters:
//   - residual: where the numbers go.
//   - parameter: the number of bits after the one, at most 30.
func (r *Reader) Rice(residual []int64, parameter int) {
	// The upper bits of any number show whether all of them fit.
	var union uint64

	// Local copies spare most codes the trips to memory.
	window, place := r.window, r.at

	// The word starts with the next bits. The second number is how many of them it is sure to hold.
	word, held := uint64(0), 0

	for at := range residual {
		zeros := bits.LeadingZeros64(word)
		size := zeros + 1 + parameter

		first := place >> byteShift
		if size > held && first+wordSize <= len(window) {
			word, held = binary.BigEndian.Uint64(window[first:])<<(place&bitMask), maxWidth

			zeros = bits.LeadingZeros64(word)
			size = zeros + 1 + parameter
		}

		var folded uint64

		//nolint:gosec // With no zeros, the subtraction wraps around and the addition wraps back.
		if size <= held {
			// The bits taken start with the one. It is worth as much as a zero, so one zero fewer counts.
			folded = uint64(zeros-1)<<(parameter&wordMask) + word<<(zeros&wordMask)>>((wordBits-1-parameter)&wordMask)

			word <<= size & wordMask

			held -= size

			place += size
		} else {
			// The code is long, or near the end of the window.
			r.at = place
			folded = uint64(r.Unary())<<parameter | uint64(r.Unsigned(parameter))
			window, place, held = r.window, r.at, 0
		}

		union |= folded

		residual[at] = int64(folded>>1) ^ -int64(folded&1) //nolint:gosec // The index is in range.
	}

	r.at = place

	if r.err == nil && union>>residualBits != 0 {
		r.fail(ErrOverflow)
	}
}

// Signed reads a run of signed numbers of the same width.
//
// Parameters:
//   - numbers: where the numbers go.
//   - width: the number of bits in each number, from 1 to 57.
func (r *Reader) Signed(numbers []int64, width int) {
	for at := range numbers {
		numbers[at] = int64(r.peek(width)) >> (wordBits - width) //nolint:gosec // The top bit is the sign.

		r.at += width
	}
}

// Unary reads a number that is coded as that many zeros and a one.
//
// Returns:
//   - int: the number.
func (r *Reader) Unary() int {
	zeros := 0

	for {
		word := r.peek(1)
		if r.err != nil {
			return 0
		}

		held := min(wordBits-r.at&bitMask, len(r.window)<<byteShift-r.at)
		run := bits.LeadingZeros64(word)

		if run < held {
			r.at += run + 1

			return zeros + run
		}

		r.at += held
		zeros += held
	}
}

// Unsigned reads an unsigned number.
//
// Parameters:
//   - width: the number of bits, from 0 to 31.
//
// Returns:
//   - int: the number.
func (r *Reader) Unsigned(width int) int {
	word := r.peek(width)

	r.at += width

	return int(word >> (wordBits - width)) //nolint:gosec // At most 31 bits are left.
}

// fail ends the reading of the frame.
//
// Parameters:
//   - err: why it ends.
func (r *Reader) fail(err error) {
	// With no bytes in the window, every read gives zeros.
	r.err, r.window = err, nil
}

// peek returns the next bits without moving past them.
//
// Parameters:
//   - width: the number of bits wanted, at most 57.
//
// Returns:
//   - uint64: a word whose uppermost bits are the next ones. It holds at least the bits wanted, and
//     zeros after the last bit of the frame's bytes.
func (r *Reader) peek(width int) uint64 {
	first := r.at >> byteShift
	if first+wordSize <= len(r.window) {
		return binary.BigEndian.Uint64(r.window[first:]) << (r.at & bitMask)
	}

	return r.peekEnd(width)
}

// peekEnd does the work of peek near the end of the window.
//
// Parameters:
//   - width: the number of bits wanted, at most 57.
//
// Returns:
//   - uint64: the word, or 0 when the frame ends before the bits wanted.
func (r *Reader) peekEnd(width int) uint64 {
	for r.err == nil && r.at+width > len(r.window)<<byteShift {
		longer, err := r.source.More()
		if err != nil {
			r.fail(err)
		} else {
			r.window = longer
		}
	}

	if r.err != nil {
		return 0
	}

	var tail [wordSize]byte

	copy(tail[:], r.window[r.at>>byteShift:])

	return binary.BigEndian.Uint64(tail[:]) << (r.at & bitMask)
}
