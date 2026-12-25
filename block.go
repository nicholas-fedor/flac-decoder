// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"errors"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/subframe"
)

// block holds the samples of a frame and the silence before them.
type block struct {
	// samples holds the samples of every channel, one channel after the other.
	samples []int64
	// channels holds the part of samples of each channel, or nothing when there is no frame.
	channels [][]int64
	// silence is the number of silent samples of each channel that Read has yet to give before the
	// frame.
	silence int64
	// at is the index in each channel of the first sample that Read has not given.
	at int
}

// noSide is the side channel of a frame that has none.
const noSide = -1

// errOutOfRange means that a frame holds a sample that its bit depth cannot.
var errOutOfRange = errors.New("sample outside the bit depth")

// decode decodes the subframes of a frame into the block.
//
// Parameters:
//   - reader: the frame's bits, from the end of the header onward. It moves to the end of the last
//     subframe.
//   - header: the frame's header, with a bit depth.
//
// Returns:
//   - error: why the frame is damaged, or an error from the reader.
func (b *block) decode(reader *bits.Reader, header frame.Header) error {
	b.resize(header.Channels, header.BlockSize)

	side := sideChannel(header.Decorrelation)

	for index, samples := range b.channels {
		stored := header.BitDepth
		if index == side {
			stored++
		}

		err := subframe.Decode(samples, reader, stored)
		if err != nil {
			return err //nolint:wrapcheck // The decoder tells the errors apart and drops them.
		}
	}

	if side != noSide {
		correlate(b.channels[0], b.channels[1], header.Decorrelation)
	}

	if !fits(b.samples, header.BitDepth) {
		return errOutOfRange
	}

	return nil
}

// drop forgets the frame and the silence.
func (b *block) drop() {
	b.channels = b.channels[:0]
	b.silence = 0
}

// interleave gives the next samples, one from each channel in turn.
//
// Parameters:
//   - dst: where the samples go.
//   - channels: the number of channels.
//
// Returns:
//   - int: the number of samples given, a multiple of the number of channels.
func (b *block) interleave(dst []int32, channels int) int {
	count := int(min(int64(len(dst)/channels), b.left()))

	if b.silence > 0 {
		count = int(min(int64(count), b.silence))

		clear(dst[:count*channels])

		b.silence -= int64(count)

		return count * channels
	}

	for index, samples := range b.channels {
		for group, sample := range samples[b.at : b.at+count] {
			dst[group*channels+index] = int32(sample) //nolint:gosec // The bit depth is at most 32.
		}
	}

	b.at += count

	return count * channels
}

// left returns how many samples of each channel are not given yet, silence included.
//
// Returns:
//   - int64: the number.
func (b *block) left() int64 {
	if len(b.channels) == 0 {
		return b.silence
	}

	return b.silence + int64(len(b.channels[0])-b.at)
}

// resize makes room for a frame with no silence before it.
//
// Parameters:
//   - channels: the number of channels.
//   - size: the number of samples of each channel.
func (b *block) resize(channels, size int) {
	b.samples = slices.Grow(b.samples[:0], channels*size)[:channels*size]
	b.channels = b.channels[:0]
	b.silence, b.at = 0, 0

	for samples := range slices.Chunk(b.samples, size) {
		b.channels = append(b.channels, samples)
	}
}

// silent reports whether the frame holds only silence. A constant value in a channel is silence too.
//
// Returns:
//   - bool: whether it does.
func (b *block) silent() bool {
	for _, samples := range b.channels {
		if slices.ContainsFunc(samples, func(sample int64) bool { return sample != samples[0] }) {
			return false
		}
	}

	return true
}

// skip leaves out the next samples.
//
// Parameters:
//   - count: the number of samples of each channel, at most as many as are left.
func (b *block) skip(count int64) {
	silent := min(count, b.silence)

	b.silence -= silent

	b.at += int(count - silent)
}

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

// fits reports whether every sample lies in the range of a bit depth.
//
// Parameters:
//   - samples: the samples.
//   - bitDepth: the bit depth.
//
// Returns:
//   - bool: whether they do.
func fits(samples []int64, bitDepth int) bool {
	lowest := int64(-1) << (bitDepth - 1)

	// Counted from the lowest sample, those in range have no bit above the bit depth.
	var union uint64

	// Four samples at a time spare most of the work of the loop itself.
	//
	//nolint:gosec // A negative number gets high bits.
	for len(samples) >= 4 {
		group := (*[4]int64)(samples)

		union |= uint64(group[0]-lowest) | uint64(group[1]-lowest) | uint64(group[2]-lowest) | uint64(group[3]-lowest)

		samples = samples[4:]
	}

	for _, sample := range samples {
		union |= uint64(sample - lowest) //nolint:gosec // A negative number gets high bits.
	}

	return union>>bitDepth == 0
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
