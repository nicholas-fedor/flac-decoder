// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package block

import (
	"errors"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/subframe"
)

// Block holds the samples of a frame and the silence before them. The zero Block has neither.
type Block struct {
	// samples holds the samples of every channel, one channel after the other.
	samples []int64
	// channels holds the part of samples of each channel, or nothing when there is no frame.
	channels [][]int64
	// Silence is the number of silent samples of each channel that are not given yet. They come before the frame, or
	// stand alone. [Block.Decode] and [Block.Drop] clear it, so the caller sets it after them.
	Silence int64
	// at is the index in each channel of the first sample of the frame that is not given yet.
	at int
	// crc is the CRC-16 read last.
	crc int
}

// crcWidth is the number of bits in the CRC-16 that ends a frame.
const crcWidth = 16

// Errors for bytes that are not a whole frame.
var (
	// errNoBitDepth means that nothing gives the bit depth of a frame.
	errNoBitDepth = errors.New("no bit depth")
	// errOutOfRange means that a frame holds a sample that its bit depth cannot.
	errOutOfRange = errors.New("sample outside the bit depth")
	// errChecksum means that the CRC-16 of a frame does not match its bytes.
	errChecksum = errors.New("wrong CRC-16")
)

// Checksum returns the CRC-16 that [Block.Decode] has read last. It stays after [Block.Drop].
//
// Returns:
//   - int: the CRC-16, or 0 before the first one.
func (b *Block) Checksum() int {
	return b.crc
}

// Decode decodes a frame into the block, in place of what it holds. It checks that every sample fits the bit depth and
// that the CRC-16 matches. After an error, the block holds nothing.
//
// Parameters:
//   - reader: the frame's bits, from the end of the header onward. It moves to the end of the frame, or as far as the
//     frame can be read.
//   - header: the frame's header. Its bit depth is 0 when nothing gives it, which is an error.
//
// Returns:
//   - error: why the bytes are not a whole frame, or an error from the reader.
func (b *Block) Decode(reader *bits.Reader, header frame.Header) error {
	b.Drop()

	if header.BitDepth == 0 {
		return errNoBitDepth
	}

	b.resize(header.Channels, header.BlockSize)

	err := b.fill(reader, header)
	if err == nil {
		err = b.verify(reader)
	}

	if err != nil {
		b.Drop()
	}

	return err
}

// Drop forgets the frame and the silence.
func (b *Block) Drop() {
	b.channels = b.channels[:0]
	b.Silence, b.at = 0, 0
}

// HasFrame reports whether samples of the frame are left.
//
// Returns:
//   - bool: whether some are.
func (b *Block) HasFrame() bool {
	return len(b.channels) > 0 && b.at < len(b.channels[0])
}

// Interleave gives the next samples, one from each channel in turn. The silence comes first, as zeros. A call that
// gives silence stops at its end, even when more samples fit.
//
// Parameters:
//   - dst: where the samples go.
//   - channels: the number of channels.
//
// Returns:
//   - int: the number of samples given, a multiple of the number of channels.
func (b *Block) Interleave(dst []int32, channels int) int {
	count := int(min(int64(len(dst)/channels), b.Left()))

	if b.Silence > 0 {
		count = int(min(int64(count), b.Silence))

		clear(dst[:count*channels])

		b.Silence -= int64(count)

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

// Left returns how many samples of each channel are not given yet, silence included.
//
// Returns:
//   - int64: the number.
func (b *Block) Left() int64 {
	if !b.HasFrame() {
		return b.Silence
	}

	return b.Silence + int64(len(b.channels[0])-b.at)
}

// Silent reports whether the frame holds only silence. A constant value in a channel is silence too.
//
// Returns:
//   - bool: whether it does.
func (b *Block) Silent() bool {
	for _, samples := range b.channels {
		if slices.ContainsFunc(samples, func(sample int64) bool { return sample != samples[0] }) {
			return false
		}
	}

	return true
}

// Skip leaves out the next samples.
//
// Parameters:
//   - count: the number of samples of each channel, at most as many as are left.
func (b *Block) Skip(count int64) {
	silent := min(count, b.Silence)

	b.Silence -= silent

	b.at += int(count - silent)
}

// fill decodes the subframes into the channels.
//
// Parameters:
//   - reader: the frame's bits, from the end of the header onward. It moves to the end of the last subframe.
//   - header: the frame's header, with a bit depth.
//
// Returns:
//   - error: why the subframes are damaged, or an error from the reader.
func (b *Block) fill(reader *bits.Reader, header frame.Header) error {
	side := sideChannel(header.Decorrelation)

	for index, samples := range b.channels {
		stored := header.BitDepth
		if index == side {
			stored++
		}

		err := subframe.Decode(samples, reader, stored)
		if err != nil {
			return err //nolint:wrapcheck // The caller tells the errors apart.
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

// resize makes room for a frame in a block that holds nothing.
//
// Parameters:
//   - channels: the number of channels.
//   - size: the number of samples of each channel.
func (b *Block) resize(channels, size int) {
	b.samples = slices.Grow(b.samples[:0], channels*size)[:channels*size]

	for samples := range slices.Chunk(b.samples, size) {
		b.channels = append(b.channels, samples)
	}
}

// verify reads the CRC-16 after the subframes and checks it.
//
// Parameters:
//   - reader: the frame's bits, from the end of the last subframe onward. It moves to the end of the frame.
//
// Returns:
//   - error: an error when the CRC-16 does not match, or one from the reader.
func (b *Block) verify(reader *bits.Reader) error {
	reader.Align()

	b.crc = reader.Unsigned(crcWidth)

	err := reader.Err()
	if err != nil {
		return err //nolint:wrapcheck // The caller tells the errors apart.
	}

	if !frame.CheckCRC(reader.Consumed()) {
		return errChecksum
	}

	return nil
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
