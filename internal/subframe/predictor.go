// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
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

	accumulate(samples, order)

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

// accumulate turns the residual of a fixed subframe into its samples.
//
// The residual of order 1 holds the difference of each sample from the one before it. Each order above
// that takes the differences once more. A running sum undoes one order.
//
// Parameters:
//   - samples: the warm-up samples and the residual after them, which the samples replace.
//   - order: the number of warm-up samples.
func accumulate(samples []int64, order int) {
	// The warm-up samples are not differences yet. The first one stays as it is, and each one after it
	// becomes a difference taken once more than the one before.
	for first := 1; first < order; first++ {
		for at := order - 1; at >= first; at-- {
			samples[at] -= samples[at-1]
		}
	}

	for first := order - 1; first >= 0; first-- {
		var sum int64

		sums := samples[first:]
		for at, difference := range sums {
			sum += difference

			sums[at] = sum
		}
	}
}

// predict turns the residual of a linear subframe into its samples.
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
	order := len(coefficients)

	for at := range samples[order:min(maxOrder, len(samples))] {
		var sum int64

		for index, sample := range samples[at : at+order] {
			sum += coefficients[index] * sample
		}

		samples[at+order] += sum >> shift
	}

	if len(samples) > maxOrder {
		predictRest(samples, coefficients, shift)
	}
}

// predictRest does the work of predict from the 33rd sample onward.
//
// Every sample has 32 before it there, so each order can take its products from fixed places. That
// needs no loop over the coefficients and no check of an index.
//
// Parameters:
//   - samples: the first 32 samples and the residual after them, which the samples replace.
//   - coefficients: the coefficients, the one for the oldest sample first.
//   - shift: the number of low bits to drop from each sum.
//
//nolint:mnd // The cases count steps of 4 products, and each product takes the place it names.
func predictRest(samples, coefficients []int64, shift int) {
	var weights [maxOrder]int64

	copy(weights[maxOrder-len(coefficients):], coefficients)

	steps := (len(coefficients) + 3) / 4

	for at := range samples[maxOrder:] {
		past := (*[maxOrder + 1]int64)(samples[at:])

		var sum int64

		switch steps {
		case 8:
			sum += products(&weights, past, 0)

			fallthrough
		case 7:
			sum += products(&weights, past, 4)

			fallthrough
		case 6:
			sum += products(&weights, past, 8)

			fallthrough
		case 5:
			sum += products(&weights, past, 12)

			fallthrough
		case 4:
			sum += products(&weights, past, 16)

			fallthrough
		case 3:
			sum += products(&weights, past, 20)

			fallthrough
		case 2:
			sum += products(&weights, past, 24)

			fallthrough
		default:
			sum += products(&weights, past, 28)
		}

		// The mask changes no shift, but spares the check for a longer one.
		past[maxOrder] += sum >> (shift & maxShift)
	}
}

// products adds the products of 4 coefficients and samples.
//
// Parameters:
//   - weights: the coefficients.
//   - past: the samples.
//   - at: the index of the first of each.
//
// Returns:
//   - int64: the sum.
func products(weights *[maxOrder]int64, past *[maxOrder + 1]int64, at int) int64 {
	return weights[at]*past[at] + weights[at+1]*past[at+1] + weights[at+2]*past[at+2] + weights[at+3]*past[at+3]
}
