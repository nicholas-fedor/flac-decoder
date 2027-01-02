// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import "math/bits"

// Subframe holds the samples of a channel and how a subframe stores them.
type Subframe struct {
	// Samples holds the samples, wasted bits included.
	Samples []int64
	// Coefficients holds the coefficients of a linear subframe, the one for the newest sample first.
	Coefficients []int64
	// Partitions holds how each partition of the residual is stored. Their number is a power of 2.
	Partitions []Partition
	// Type is the type.
	Type int
	// BitDepth is the number of bits in a sample, wasted bits included.
	BitDepth int
	// Wasted is the number of low bits that are 0 in every sample.
	Wasted int
	// Precision is the number of bits in a coefficient.
	Precision int
	// Shift is the number of low bits dropped from each prediction.
	Shift int
}

// Partition holds how a partition of a residual is stored.
type Partition struct {
	// Parameter is the Rice parameter.
	Parameter int
	// Escaped is the number of bits in each number of an escaped partition, which has no parameter.
	Escaped int
}

// Subframe types.
const (
	// Constant is the type of a subframe that holds one sample.
	Constant = 0
	// Verbatim is the type of a subframe that holds every sample.
	Verbatim = 1
	// Fixed is the type of a fixed subframe of order 0. The order is added to it.
	Fixed = 8
	// Linear is the type of a linear subframe of order 0, which does not exist. The order is added
	// to it.
	Linear = 31
)

// Unescaped is the Escaped of a partition that holds Rice codes.
const Unescaped = -1

// Widths of the fields of a subframe.
const (
	// typeWidth is the number of bits in the reserved bit and the type.
	typeWidth = 7
	// precisionWidth is the number of bits in the precision.
	precisionWidth = 4
	// shiftWidth is the number of bits in the shift.
	shiftWidth = 5
	// methodWidth is the number of bits in the coding method.
	methodWidth = 2
	// partitionOrderWidth is the number of bits in the partition order.
	partitionOrderWidth = 4
	// narrowWidth is the number of bits in a parameter of coding method 0. Coding method 1 has a bit
	// more.
	narrowWidth = 4
	// narrowEscape is the parameter that marks an escaped partition of coding method 0.
	narrowEscape = 15
	// wideEscape is the parameter that marks an escaped partition of coding method 1.
	wideEscape = 31
	// escapedWidth is the number of bits in the width of an escaped partition's numbers.
	escapedWidth = 5
)

// Audio encodes the subframes of a frame.
//
// Parameters:
//   - subframes: the subframe of each channel.
//
// Returns:
//   - []byte: the bytes between the frame's header and its CRC-16.
func Audio(subframes ...Subframe) []byte {
	var out Bits

	for _, subframe := range subframes {
		subframe.write(&out)
	}

	return out.Bytes()
}

// linearResidual computes the residual of a linear subframe.
//
// Parameters:
//   - stored: the samples without their wasted bits.
//
// Returns:
//   - []int64: how far each sample after the warm-up samples is from its prediction.
func (s Subframe) linearResidual(stored []int64) []int64 {
	residual := make([]int64, 0, len(stored))

	for at := len(s.Coefficients); at < len(stored); at++ {
		var sum int64

		for back, coefficient := range s.Coefficients {
			sum += coefficient * stored[at-1-back]
		}

		residual = append(residual, stored[at]-sum>>s.Shift)
	}

	return residual
}

// write encodes the subframe.
//
// Parameters:
//   - out: where the bits go.
func (s Subframe) write(out *Bits) {
	out.Unsigned(uint64(s.Type), typeWidth) //nolint:gosec // No type is negative.

	if s.Wasted > 0 {
		out.Unsigned(1, 1)
		out.Unary(s.Wasted - 1)
	} else {
		out.Unsigned(0, 1)
	}

	stored := make([]int64, 0, len(s.Samples))
	for _, sample := range s.Samples {
		stored = append(stored, sample>>s.Wasted)
	}

	width := s.BitDepth - s.Wasted

	switch {
	case s.Type == Constant:
		out.Signed(stored[0], width)
	case s.Type > Linear:
		order := s.Type - Linear

		writeAll(out, stored[:order], width)
		out.Unsigned(uint64(s.Precision-1), precisionWidth) //nolint:gosec // No precision is below 1.
		out.Signed(int64(s.Shift), shiftWidth)
		writeAll(out, s.Coefficients, s.Precision)
		s.writeResidual(out, s.linearResidual(stored), order)
	case s.Type >= Fixed:
		order := s.Type - Fixed

		writeAll(out, stored[:order], width)
		s.writeResidual(out, differences(stored, order), order)
	default:
		writeAll(out, stored, width)
	}
}

// writeResidual encodes a residual in the first coding method that holds its Rice parameters.
//
// Parameters:
//   - out: where the bits go.
//   - residual: the residual.
//   - order: the number of warm-up samples before it.
func (s Subframe) writeResidual(out *Bits, residual []int64, order int) {
	method, escape := 0, narrowEscape

	for _, partition := range s.Partitions {
		if partition.Parameter >= narrowEscape {
			method, escape = 1, wideEscape
		}
	}

	out.Unsigned(uint64(method), methodWidth)
	out.Unsigned(uint64(bits.Len(uint(len(s.Partitions)))-1), partitionOrderWidth) //nolint:gosec // Not negative.

	size := len(s.Samples) / len(s.Partitions)
	end := size - order

	for _, partition := range s.Partitions {
		if partition.Escaped == Unescaped {
			out.Unsigned(uint64(partition.Parameter), narrowWidth+method) //nolint:gosec // Not negative.

			for _, number := range residual[:end] {
				out.Rice(number, partition.Parameter)
			}
		} else {
			out.Unsigned(uint64(escape), narrowWidth+method)
			out.Unsigned(uint64(partition.Escaped), escapedWidth) //nolint:gosec // Not negative.
			writeAll(out, residual[:end], partition.Escaped)
		}

		residual, end = residual[end:], size
	}
}

// differences computes the residual of a fixed subframe.
//
// A fixed predictor of order n leaves the difference between neighbors taken n times over.
//
// Parameters:
//   - stored: the samples without their wasted bits.
//   - order: the order.
//
// Returns:
//   - []int64: the residual after the warm-up samples.
func differences(stored []int64, order int) []int64 {
	residual := stored

	for range order {
		next := make([]int64, 0, len(residual))
		for at := 1; at < len(residual); at++ {
			next = append(next, residual[at]-residual[at-1])
		}

		residual = next
	}

	return residual
}

// writeAll encodes numbers of the same width.
//
// Parameters:
//   - out: where the bits go.
//   - numbers: the numbers.
//   - width: the number of bits in each.
func writeAll(out *Bits, numbers []int64, width int) {
	for _, number := range numbers {
		out.Signed(number, width)
	}
}
