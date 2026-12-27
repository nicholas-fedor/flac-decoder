// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package block

import "github.com/nicholas-fedor/flac-decoder/frame"

// noSide is the side channel of a frame that has none.
const noSide = -1

// correlate turns two channels back into left and right.
//
// Parameters:
//   - first: the first channel, which becomes the left one.
//   - second: the second channel, which becomes the right one.
//   - stored: how the frame stores them.
func correlate(first, second []int64, stored frame.Decorrelation) {
	second = second[:len(first)]

	switch stored {
	case frame.LeftSide:
		for at, left := range first {
			second[at] = left - second[at]
		}
	case frame.SideRight:
		for at, right := range second {
			first[at] += right
		}
	case frame.MidSide:
		for at, side := range second {
			// The sum and the difference of two numbers are both odd or both even. The side channel
			// keeps the bit that halving the sum dropped.
			sum := first[at]<<1 | side&1

			first[at], second[at] = (sum+side)>>1, (sum-side)>>1
		}
	default:
	}
}

// sideChannel returns which channel of a frame holds a difference, which takes one more bit.
//
// Parameters:
//   - stored: how the frame stores its channels.
//
// Returns:
//   - int: the index of the channel, or -1 when no channel does.
func sideChannel(stored frame.Decorrelation) int {
	switch stored {
	case frame.LeftSide, frame.MidSide:
		return 1
	case frame.SideRight:
		return 0
	default:
		return noSide
	}
}
