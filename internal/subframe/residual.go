// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import "github.com/nicholas-fedor/flac-decoder/internal/bits"

// Fields of a residual.
const (
	// methodWidth is the number of bits in the coding method.
	methodWidth = 2
	// lastMethod is the last coding method that is not reserved.
	lastMethod = 1
	// orderWidth is the number of bits in the partition order.
	orderWidth = 4
	// parameterWidth is the number of bits in a Rice parameter of the first coding method. The second
	// one has a bit more.
	parameterWidth = 4
	// escapeWidth is the number of bits in the size of an escaped partition's numbers.
	escapeWidth = 5
)

// decodeResidual decodes the residual of a subframe.
//
// The residual is split into partitions of the same size, where the first is shorter by the warm-up
// samples. Each has its own Rice parameter, or an escape code and numbers of a fixed size.
//
// Parameters:
//   - samples: the samples of the block. The residual goes after the warm-up samples.
//   - reader: the frame's bits.
//   - order: the number of warm-up samples.
//
// Returns:
//   - error: [ErrMalformed], or an error from the reader.
func decodeResidual(samples []int64, reader *bits.Reader, order int) error {
	method := reader.Unsigned(methodWidth)
	partitionOrder := reader.Unsigned(orderWidth)
	size := len(samples) >> partitionOrder

	if method > lastMethod || size<<partitionOrder != len(samples) || size < order {
		return ErrMalformed
	}

	width := parameterWidth + method
	escape := 1<<width - 1

	for start, end := order, size; end <= len(samples); start, end = end, end+size {
		parameter := reader.Unsigned(width)
		if parameter == escape {
			decodeEscaped(samples[start:end], reader)
		} else {
			reader.Rice(samples[start:end], parameter)
		}

		if reader.Err() != nil {
			return reader.Err() //nolint:wrapcheck // The caller tells the reader's errors apart.
		}
	}

	return nil
}

// decodeEscaped decodes a partition whose numbers have a fixed size.
//
// Parameters:
//   - residual: where the numbers go.
//   - reader: the frame's bits, from the size onward.
func decodeEscaped(residual []int64, reader *bits.Reader) {
	width := reader.Unsigned(escapeWidth)
	if width == 0 {
		clear(residual)

		return
	}

	reader.Signed(residual, width)
}
