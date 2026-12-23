// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/bits"
)

// maxOrder is the most samples a prediction is made from.
const maxOrder = 32

// Fields of a linear subframe.
const (
	// precisionWidth is the number of bits in the size of a coefficient minus 1.
	precisionWidth = 4
	// maxPrecision is the most bits a coefficient can have.
	maxPrecision = 15
	// shiftWidth is the number of bits in the shift, which is a signed number.
	shiftWidth = 5
	// maxShift is the largest shift that is not negative.
	maxShift = 1<<(shiftWidth-1) - 1
)

// fixedCoefficients holds the coefficients of each fixed order, the one for the oldest sample first.
var fixedCoefficients = [...][]int64{
	{},
	{1},
	{-1, 2},
	{1, -3, 3},
	{-1, 4, -6, 4},
}

// decodeFixed decodes the samples of a fixed subframe.
//
// Parameters:
//   - samples: where the samples go.
//   - reader: the frame's bits, from the warm-up samples onward.
//   - bitDepth: the number of bits in a sample.
//   - order: the number of samples a prediction is made from.
//
// Returns:
//   - error: [ErrMalformed], or an error from the reader.
func decodeFixed(samples []int64, reader *bits.Reader, bitDepth, order int) error {
	if order >= len(samples) {
		return ErrMalformed
	}

	reader.Signed(samples[:order], bitDepth)

	err := decodeResidual(samples, reader, order)
	if err != nil {
		return err
	}

	predict(samples, fixedCoefficients[order], 0)

	return nil
}

// decodeLinear decodes the samples of a linear subframe.
//
// Parameters:
//   - samples: where the samples go.
//   - reader: the frame's bits, from the warm-up samples onward.
//   - bitDepth: the number of bits in a sample.
//   - order: the number of samples a prediction is made from.
//
// Returns:
//   - error: [ErrMalformed], or an error from the reader.
func decodeLinear(samples []int64, reader *bits.Reader, bitDepth, order int) error {
	if order >= len(samples) {
		return ErrMalformed
	}

	reader.Signed(samples[:order], bitDepth)

	precision := reader.Unsigned(precisionWidth) + 1
	shift := reader.Unsigned(shiftWidth)

	if precision > maxPrecision || shift > maxShift {
		return ErrMalformed
	}

	var stored [maxOrder]int64

	coefficients := stored[:order]
	reader.Signed(coefficients, precision)

	// The stream holds the coefficient for the newest sample first.
	slices.Reverse(coefficients)

	err := decodeResidual(samples, reader, order)
	if err != nil {
		return err
	}

	predict(samples, coefficients, shift)

	return nil
}

// predict turns the residual of a block into its samples.
//
// No sum of a valid stream overflows. It adds at most 32 products of a 15-bit coefficient and a
// 33-bit sample.
//
// Parameters:
//   - samples: the warm-up samples and the residual after them, which the samples replace.
//   - coefficients: the coefficients, the one for the oldest sample first. There are as many as
//     warm-up samples.
//   - shift: the number of low bits to drop from each sum.
func predict(samples, coefficients []int64, shift int) {
	for at := range samples[len(coefficients):] {
		past := samples[at : at+len(coefficients)]

		var sum int64

		for index, coefficient := range coefficients {
			sum += coefficient * past[index]
		}

		samples[at+len(coefficients)] += sum >> shift
	}
}
