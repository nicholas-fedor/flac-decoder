// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import "github.com/nicholas-fedor/flac-decoder/frame"

// Numbering is what the coded numbers of a stream count, as the number of samples that one step of a number stands for.
// It is 1 when they count samples, and 0 while nothing has shown it.
type Numbering int

// Accounts reports whether the bytes between two frames can have held those that are missing there. One more frame can
// be gone without a trace.
//
// Parameters:
//   - before: the header of the frame before the gap.
//   - missing: the number of samples that are missing.
//   - lost: the number of bytes.
//   - size: the mean size of a frame in bytes.
//
// Returns:
//   - bool: whether they can. Frames differ in size, so half the bytes are enough.
func (n Numbering) Accounts(before frame.Header, missing, lost, size int64) bool {
	return (missing/n.Unit(before)-1)*size <= 2*lost
}

// After returns the index of the first sample after a frame.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index.
func (n Numbering) After(header frame.Header) int64 {
	return n.First(header) + int64(header.BlockSize)
}

// Bound returns the index up to which the samples of a frame are its own. Where the numbers count frames, a block that
// is longer than the step runs into the samples of the next number.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index, or 0 for the zero Header.
func (n Numbering) Bound(header frame.Header) int64 {
	return n.First(header) + min(int64(header.BlockSize), n.Unit(header))
}

// CountsFrames reports whether the number of a frame counts frames. Otherwise it counts samples.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it does.
func (n Numbering) CountsFrames(header frame.Header) bool {
	// A number that is too high to count frames is the index itself.
	return n > 1 && !header.Variable && (header.Number == 0 || n.First(header) != header.Number)
}

// First returns the index of the first sample of a frame.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index.
func (n Numbering) First(header frame.Header) int64 {
	return header.FirstSample(int(n))
}

// Restarts reports whether the index of a frame is not above that of the frame before it.
//
// Parameters:
//   - before: the header of the frame before, or the zero Header when there is none.
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it is not.
func (n Numbering) Restarts(before, header frame.Header) bool {
	switch {
	case before.BlockSize == 0:
		return false
	case header.Variable == before.Variable:
		// Both numbers count the same, whatever that is. The first frames have yet to show it.
		return header.Number <= before.Number
	default:
		return n.First(header) <= n.First(before)
	}
}

// Revised returns what the numbers count once the first two headers in a row have been seen.
//
// Parameters:
//   - before: the first of the two.
//   - header: the one after it.
//
// Returns:
//   - Numbering: what they count. It is the same as before when the two show nothing new.
func (n Numbering) Revised(before, header frame.Header) Numbering {
	ahead := header.Number - before.Number

	switch {
	case before.Variable || header.Variable:
		return n
	case ahead == int64(before.BlockSize):
		return 1
	case ahead == 1 && n == 1:
		return Numbering(before.BlockSize)
	default:
		return n
	}
}

// Unit returns how far the index goes up from a frame to the next one.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the number of samples.
func (n Numbering) Unit(header frame.Header) int64 {
	if n.CountsFrames(header) {
		return int64(n)
	}

	return int64(header.BlockSize)
}
