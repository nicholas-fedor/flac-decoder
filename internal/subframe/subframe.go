// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"errors"

	"github.com/nicholas-fedor/flac-decoder/internal/bits"
)

// Types of subframes.
const (
	// constant is the type of a subframe that holds one sample.
	constant = 0
	// verbatim is the type of a subframe that holds every sample.
	verbatim = 1
	// firstFixed is the type of a fixed subframe of order 0.
	firstFixed = 8
	// lastFixed is the type of a fixed subframe of order 4.
	lastFixed = 12
	// firstLinear is the type of a linear subframe of order 1.
	firstLinear = 32
	// lastLinear is the type of a linear subframe of order 32.
	lastLinear = 63
)

// Fields of a subframe header.
const (
	// kindWidth is the number of bits in the type and the reserved bit before it. No type has the
	// reserved bit set.
	kindWidth = 7
	// wastedWidth is the number of bits in the flag for wasted bits.
	wastedWidth = 1
)

// ErrMalformed means that a subframe holds a value that the format reserves or forbids.
var ErrMalformed = errors.New("malformed subframe")

// Decode decodes a subframe.
//
// Damage can go unnoticed, so the samples are right only when the frame's CRC-16 is. After an error
// they hold nothing of use.
//
// Parameters:
//   - samples: where the samples go, one for each sample of the frame's block.
//   - reader: the frame's bits, from the start of the subframe. Decode moves it to the end.
//   - bitDepth: the number of bits in a sample of the channel, which is one more for a side channel.
//
// Returns:
//   - error: [ErrMalformed], or an error from the reader.
func Decode(samples []int64, reader *bits.Reader, bitDepth int) error {
	kind := reader.Unsigned(kindWidth)
	wasted := 0

	if reader.Unsigned(wastedWidth) != 0 {
		wasted = reader.Unary() + 1
	}

	if wasted >= bitDepth {
		return ErrMalformed
	}

	err := decodeKind(samples, reader, bitDepth-wasted, kind)
	if err != nil {
		return err
	}

	if wasted > 0 {
		for at := range samples {
			samples[at] <<= wasted
		}
	}

	return reader.Err() //nolint:wrapcheck // The caller tells the reader's errors apart.
}

// decodeKind decodes the samples of a subframe of any type.
//
// Parameters:
//   - samples: where the samples go.
//   - reader: the frame's bits, from the end of the subframe header onward.
//   - bitDepth: the number of bits in a sample as the subframe stores it.
//   - kind: the type.
//
// Returns:
//   - error: [ErrMalformed], or an error from the reader.
func decodeKind(samples []int64, reader *bits.Reader, bitDepth, kind int) error {
	switch {
	case kind == constant:
		reader.Signed(samples[:1], bitDepth)

		value := samples[0]
		for at := range samples {
			samples[at] = value
		}

		return nil
	case kind == verbatim:
		reader.Signed(samples, bitDepth)

		return nil
	case kind >= firstFixed && kind <= lastFixed:
		return decodeFixed(samples, reader, bitDepth, kind-firstFixed)
	case kind >= firstLinear && kind <= lastLinear:
		return decodeLinear(samples, reader, bitDepth, kind-firstLinear+1)
	default:
		return ErrMalformed
	}
}
