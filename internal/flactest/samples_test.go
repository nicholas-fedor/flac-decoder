// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNoise checks that noise is the same for a seed, differs for others and reaches both ends of the bit depth.
func TestNoise(t *testing.T) {
	t.Parallel()

	made := Noise(1, 2, 1000, 4)

	assert.Equal(t, made, Noise(1, 2, 1000, 4))
	assert.NotEqual(t, made, Noise(2, 2, 1000, 4))
	assert.Equal(t, byte(Stereo), made.Layout)

	for _, samples := range made.Channels {
		lowest, highest := int64(math.MaxInt64), int64(math.MinInt64)
		for _, sample := range samples {
			lowest, highest = min(lowest, sample), max(highest, sample)
		}

		assert.Equal(t, [2]int64{-8, 7}, [2]int64{lowest, highest})
	}
}

// TestSamplesHeader checks the bits of each bit depth, and that a bit depth without bits is left to STREAMINFO.
func TestSamplesHeader(t *testing.T) {
	t.Parallel()

	for bitDepth, want := range map[int]byte{8: 1, 12: 2, 15: 0, 16: BitDepth16, 20: 5, 24: 6, 32: 7} {
		samples := Samples{Channels: [][]int64{make([]int64, 0x1235)}, Layout: Mono, BitDepth: bitDepth}

		assert.Equal(t, Header{
			Stored: []byte{0x12, 0x34}, Number: 9, BlockSize: BlockSize16, SampleRate: SampleRate44100, Channels: Mono,
			BitDepth: want, Variable: false,
		}, samples.Header(9), "%d bits", bitDepth)
	}
}

// TestSamplesFrame checks that each way to store stereo puts the channels that it names in the frame, and that all of
// them leave the samples as they are.
func TestSamplesFrame(t *testing.T) {
	t.Parallel()

	samples := Samples{Channels: [][]int64{{5, -4}, {2, 3}}, Layout: Stereo, BitDepth: 8}

	for layout, want := range map[byte][]Subframe{
		Stereo:    {{Samples: []int64{5, -4}, BitDepth: 8}, {Samples: []int64{2, 3}, BitDepth: 8}},
		LeftSide:  {{Samples: []int64{5, -4}, BitDepth: 8}, {Samples: []int64{3, -7}, BitDepth: 9}},
		SideRight: {{Samples: []int64{3, -7}, BitDepth: 9}, {Samples: []int64{2, 3}, BitDepth: 8}},
		MidSide:   {{Samples: []int64{3, -1}, BitDepth: 8}, {Samples: []int64{3, -7}, BitDepth: 9}},
	} {
		for at := range want {
			want[at].Type = Verbatim
		}

		stored := samples.Stored(layout)

		assert.Equal(t, stored.Header(3).Frame(Audio(want...)), stored.Frame(3), "layout %#x", layout)
		assert.Equal(t, []int32{5, 2, -4, 3}, stored.Interleaved(), "layout %#x", layout)
	}
}

// TestConstantFrame checks that the frame holds one sample of each channel. A channel of 16 bits takes three bytes.
func TestConstantFrame(t *testing.T) {
	t.Parallel()

	samples := Samples{Channels: [][]int64{{258, 258}, {-1, -1}}, Layout: Stereo, BitDepth: 16}

	assert.Equal(t, samples.Header(4).Frame([]byte{0, 1, 2, 0, 0xff, 0xff}), samples.ConstantFrame(4))
}

// TestSilence checks that silence has 16 bits and holds only zeros.
func TestSilence(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Samples{Channels: [][]int64{{0, 0}, {0, 0}}, Layout: Stereo, BitDepth: 16}, Silence(2, 2))
}
