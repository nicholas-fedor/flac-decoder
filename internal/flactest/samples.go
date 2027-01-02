// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"encoding/binary"
	"math/rand/v2"
	"slices"
)

// Samples holds the samples of a frame and the format they are stored in.
type Samples struct {
	// Channels holds the samples of each channel.
	Channels [][]int64
	// Layout is the four channels bits of a frame header.
	Layout byte
	// BitDepth is the number of bits in a sample.
	BitDepth int
}

// The format of most samples here.
const (
	// stereoChannels is the number of channels of a stereo stream.
	stereoChannels = 2
	// usualBitDepth is the number of bits in a sample.
	usualBitDepth = 16
	// usualSampleRate is the sample rate in Hz.
	usualSampleRate = 44100
)

// Noise returns random samples that reach every bit of the bit depth. They are the same for a seed in every run.
//
// Parameters:
//   - seed: the seed.
//   - channels: the number of channels.
//   - size: the number of samples in each channel.
//   - bitDepth: the number of bits in a sample.
//
// Returns:
//   - Samples: the samples, with each channel stored as it is.
func Noise(seed uint64, channels, size, bitDepth int) Samples {
	random := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // Every run needs the same samples.

	made := Samples{Channels: nil, Layout: byte(channels - 1), BitDepth: bitDepth} //nolint:gosec // At most 8.

	for range channels {
		samples := make([]int64, 0, size)
		for range size {
			samples = append(samples, random.Int64N(1<<bitDepth)-1<<(bitDepth-1))
		}

		made.Channels = append(made.Channels, samples)
	}

	return made
}

// Silence returns 16-bit samples of zero.
//
// Parameters:
//   - channels: the number of channels.
//   - size: the number of samples in each channel.
//
// Returns:
//   - Samples: the samples, with each channel stored as it is.
func Silence(channels, size int) Samples {
	made := Samples{Channels: nil, Layout: byte(channels - 1), BitDepth: usualBitDepth} //nolint:gosec // At most 8.

	for range channels {
		made.Channels = append(made.Channels, make([]int64, size))
	}

	return made
}

// ConstantFrame encodes the samples as one frame with constant subframes. Every sample of a channel has to be the same.
// The frame then takes only a few bytes.
//
// Parameters:
//   - number: the coded number.
//
// Returns:
//   - []byte: the frame.
func (s Samples) ConstantFrame(number uint64) []byte {
	subframes := make([]Subframe, 0, len(s.Channels))
	for _, samples := range s.Channels {
		subframes = append(subframes, Subframe{
			Samples: samples[:1], Coefficients: nil, Partitions: nil, Type: Constant, BitDepth: s.BitDepth, Wasted: 0,
			Precision: 0, Shift: 0,
		})
	}

	return s.Header(number).Frame(Audio(subframes...))
}

// Frame encodes the samples as one frame with verbatim subframes.
//
// Parameters:
//   - number: the coded number.
//
// Returns:
//   - []byte: the frame.
func (s Samples) Frame(number uint64) []byte {
	return s.Header(number).Frame(s.Subframes())
}

// Header returns the header of a frame at 44.1 kHz that holds the samples.
//
// It leaves a bit depth that has no bits of its own to STREAMINFO.
//
// Parameters:
//   - number: the coded number.
//
// Returns:
//   - Header: the header, with a fixed block size.
func (s Samples) Header(number uint64) Header {
	depths := map[int]byte{8: 1, 12: 2, 16: BitDepth16, 20: 5, 24: 6, 32: 7} //nolint:mnd // The bits of each bit depth.
	size := uint16(len(s.Channels[0]) - 1)                                   //nolint:gosec // At most 65,535.

	return Header{
		Stored: binary.BigEndian.AppendUint16(nil, size), Number: number, BlockSize: BlockSize16,
		SampleRate: SampleRate44100, Channels: s.Layout, BitDepth: depths[s.BitDepth], Variable: false,
	}
}

// Interleaved returns the samples as a decoder gives them.
//
// Returns:
//   - []int32: one sample of every channel after the other.
func (s Samples) Interleaved() []int32 {
	out := make([]int32, 0, len(s.Channels)*len(s.Channels[0]))

	for at := range s.Channels[0] {
		for _, samples := range s.Channels {
			out = append(out, int32(samples[at])) //nolint:gosec // The bit depth is at most 32.
		}
	}

	return out
}

// Stored returns the samples with their two channels stored in another way.
//
// Parameters:
//   - layout: the four channels bits.
//
// Returns:
//   - Samples: the same samples.
func (s Samples) Stored(layout byte) Samples {
	s.Layout = layout

	return s
}

// Subframes encodes the samples as verbatim subframes.
//
// Returns:
//   - []byte: the bytes between the frame's header and its CRC-16.
func (s Samples) Subframes() []byte {
	channels := slices.Clone(s.Channels)
	depths := slices.Repeat([]int{s.BitDepth}, len(channels))

	if s.Layout >= LeftSide {
		left, right := channels[0], channels[1]
		side := make([]int64, 0, len(left))
		mid := make([]int64, 0, len(left))

		for at := range left {
			side = append(side, left[at]-right[at])
			mid = append(mid, (left[at]+right[at])>>1)
		}

		switch s.Layout {
		case LeftSide:
			channels[1] = side
			depths[1]++
		case SideRight:
			channels[0] = side
			depths[0]++
		default:
			channels[0], channels[1] = mid, side
			depths[1]++
		}
	}

	subframes := make([]Subframe, 0, len(channels))
	for at, samples := range channels {
		subframes = append(subframes, Subframe{
			Samples: samples, Coefficients: nil, Partitions: nil, Type: Verbatim, BitDepth: depths[at], Wasted: 0,
			Precision: 0, Shift: 0,
		})
	}

	return Audio(subframes...)
}
