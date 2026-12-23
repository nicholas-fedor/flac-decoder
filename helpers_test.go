// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// audio is a run of samples and the format it is stored in.
type audio struct {
	// channels holds the samples of each channel.
	channels [][]int64
	// layout is the channels bits of a frame header.
	layout byte
	// bitDepth is the number of bits in a sample.
	bitDepth int
}

// depthCodes maps each bit depth that a frame header can give to its bits.
var depthCodes = map[int]byte{8: 1, 12: 2, 16: 4, 20: 5, 24: 6, 32: 7}

// noise returns random audio that reaches every bit of the bit depth, the same for a seed in every
// run.
func noise(seed uint64, channels, size, bitDepth int) audio {
	random := rand.New(rand.NewPCG(seed, 0))
	made := audio{channels: nil, layout: byte(channels - 1), bitDepth: bitDepth}

	for range channels {
		samples := make([]int64, size)
		for at := range samples {
			samples[at] = random.Int64N(1<<bitDepth) - 1<<(bitDepth-1)
		}

		made.channels = append(made.channels, samples)
	}

	return made
}

// stored returns the audio with its two channels stored in one of the ways to store stereo.
func (a audio) stored(layout byte) audio {
	a.layout = layout

	return a
}

// interleaved returns the samples as Read gives them.
func (a audio) interleaved() []int32 {
	out := make([]int32, 0, len(a.channels)*len(a.channels[0]))

	for at := range a.channels[0] {
		for _, samples := range a.channels {
			out = append(out, int32(samples[at]))
		}
	}

	return out
}

// frame encodes the audio as one frame at 44.1 kHz with verbatim subframes.
func (a audio) frame(number uint64) []byte {
	size := len(a.channels[0]) - 1

	return flactest.Header{
		Stored: []byte{byte(size >> 8), byte(size)}, Number: number, BlockSize: flactest.BlockSize16,
		SampleRate: flactest.SampleRate44100, Channels: a.layout, BitDepth: depthCodes[a.bitDepth], Variable: false,
	}.Frame(a.subframes())
}

// subframes encodes the audio as verbatim subframes.
func (a audio) subframes() []byte {
	channels := slices.Clone(a.channels)
	depths := slices.Repeat([]int{a.bitDepth}, len(channels))

	if a.layout >= flactest.LeftSide {
		left, right := channels[0], channels[1]
		side := make([]int64, len(left))
		mid := make([]int64, len(left))

		for at := range left {
			side[at] = left[at] - right[at]
			mid[at] = (left[at] + right[at]) >> 1
		}

		switch a.layout {
		case flactest.LeftSide:
			channels[1] = side
			depths[1]++
		case flactest.SideRight:
			channels[0] = side
			depths[0]++
		default:
			channels[0], channels[1] = mid, side
			depths[1]++
		}
	}

	subframes := make([]flactest.Subframe, 0, len(channels))
	for at, samples := range channels {
		subframes = append(subframes, flactest.Subframe{
			Samples: samples, Coefficients: nil, Partitions: nil, Type: flactest.Verbatim, BitDepth: depths[at],
			Wasted: 0, Precision: 0, Shift: 0,
		})
	}

	return flactest.Audio(subframes...)
}

// streamInfo builds the marker and a STREAMINFO block.
func streamInfo(sampleRate uint32, channels, bitDepth int) []byte {
	return flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Last: true, Body: flactest.StreamInfo{
		Samples: 0, MinFrameSize: 0, MaxFrameSize: 0, SampleRate: sampleRate, MinBlockSize: 16, MaxBlockSize: 65535,
		Channels: byte(channels - 1), BitDepth: byte(bitDepth - 1), MD5: [16]byte{},
	}.Bytes()})
}

// readAll reads samples until an error, and returns both.
func readAll(t *testing.T, decoder *Decoder, size int) ([]int32, error) {
	t.Helper()

	var out []int32

	for buffer := make([]int32, size); ; {
		read, err := decoder.Read(buffer)
		out = append(out, buffer[:read]...)

		if err != nil {
			return out, err
		}

		require.Positive(t, read)
	}
}
