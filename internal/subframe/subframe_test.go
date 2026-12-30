// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"io"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// Limits that keep the residual of a random subframe within 32 bits.
const (
	// maxNoiseDepth is the most bits for which the residual of noise fits, whatever predicts it.
	maxNoiseDepth = 27
	// maxUnpredictedDepth is the most bits for which the residual of order 0 fits, which is the
	// samples themselves.
	maxUnpredictedDepth = 32
)

// decodeBytes decodes a subframe of some bytes, of which a chunk arrives at a time. The subframe holds
// a block of a size.
//
// It returns the samples, the offset where the reader stops and the error.
func decodeBytes(data []byte, chunk, size, bitDepth int) ([]int64, int, error) {
	reader := new(bits.Reader)
	reader.Reset(nil, 0, &flactest.Source{Data: data, Size: chunk})

	samples := make([]int64, size)
	err := Decode(samples, reader, bitDepth)

	reader.Align()

	return samples, reader.Offset(), err
}

// randomSamples returns samples of a bit depth whose low bits are wasted.
//
// Some blocks hold a slow wave, so that predictions come close. The others hold noise, which reaches
// the lowest and the highest sample.
func randomSamples(random *rand.Rand, size, bitDepth, wasted int) []int64 {
	limit := int64(1) << (bitDepth - wasted - 1)
	samples := make([]int64, size)
	slow := bitDepth > maxNoiseDepth || random.IntN(2) == 0

	var sample int64

	for at := range samples {
		if slow {
			step := max(limit/64, 1)
			sample = min(max(sample+random.Int64N(2*step+1)-step, -limit), limit-1)
		} else {
			sample = random.Int64N(2*limit) - limit
		}

		samples[at] = sample << wasted
	}

	return samples
}

// randomSubframe returns a subframe of any type whose fields fit together.
func randomSubframe(random *rand.Rand) flactest.Subframe {
	partitionOrder := random.IntN(5)
	bitDepth := 4 + random.IntN(30)
	wasted := max(random.IntN(2*bitDepth)-bitDepth, 0)
	order := random.IntN(33)
	size := (order + 1 + random.IntN(40)) << partitionOrder

	built := flactest.Subframe{
		Samples: randomSamples(random, size, bitDepth, wasted), Coefficients: nil, Partitions: nil,
		Type: flactest.Verbatim, BitDepth: bitDepth, Wasted: wasted, Precision: 0, Shift: 0,
	}

	switch random.IntN(4) {
	case 0:
		built.Type = flactest.Constant

		for at := range built.Samples {
			built.Samples[at] = built.Samples[0]
		}
	case 1:
		if order%5 == 0 && bitDepth-wasted > maxUnpredictedDepth {
			break
		}

		built.Type = flactest.Fixed + order%5
	case 2:
		if order == 0 || bitDepth > maxNoiseDepth {
			break
		}

		built.Type = flactest.Linear + order
		built.Precision = 1 + random.IntN(15)
		// The shift keeps the residual within 32 bits, whatever the coefficients.
		built.Shift = 15

		for range order {
			built.Coefficients = append(built.Coefficients, random.Int64N(1<<built.Precision)-1<<(built.Precision-1))
		}
	default:
	}

	for range 1 << partitionOrder {
		// A code of a parameter this close to the size of the numbers is short.
		partition := flactest.Partition{Parameter: random.IntN(6) + min(bitDepth, 25), Escaped: flactest.Unescaped}
		if random.IntN(4) == 0 && bitDepth < 24 {
			partition = flactest.Partition{Parameter: 0, Escaped: 31}
		}

		built.Partitions = append(built.Partitions, partition)
	}

	return built
}

// TestRandomSubframes checks that subframes with random contents decode to the samples they were
// built from, and that the reader stops at their end.
func TestRandomSubframes(t *testing.T) {
	t.Parallel()

	for seed := range uint64(4000) {
		built := randomSubframe(rand.New(rand.NewPCG(seed, 0)))
		data := flactest.Audio(built)

		samples, offset, err := decodeBytes(data, len(data), len(built.Samples), built.BitDepth)
		require.NoError(t, err, "seed %d: %+v", seed, built)
		require.Equal(t, built.Samples, samples, "seed %d: type %d", seed, built.Type)
		require.Equal(t, len(data), offset, "seed %d", seed)
	}
}

// TestMalformed checks each value that the format reserves or forbids, and the closest valid value
// where there is one.
//
// The bits of each case follow the subframe header field by field, and zeros follow them.
func TestMalformed(t *testing.T) {
	t.Parallel()

	// want is nil for the closest valid values.
	tests := []struct {
		name string
		// kind is the reserved bit and the type.
		kind uint64
		size int
		// fields holds pairs of a number and its width.
		fields [][2]int
		want   error
	}{
		{"reserved bit", 0x40, 16, nil, ErrMalformed},
		{"first type after verbatim", 2, 16, nil, ErrMalformed},
		{"last type before fixed", 7, 16, nil, ErrMalformed},
		{"fixed of order 5", 13, 16, nil, ErrMalformed},
		{"last type before linear", 31, 16, nil, ErrMalformed},
		{"fixed order as large as the block", 12, 4, nil, ErrMalformed},
		{"fixed order below the block size", 12, 5, [][2]int{{0, 32}, {0, 6}, {0, 4}, {1, 1}}, nil},
		{"linear order as large as the block", 33, 2, nil, ErrMalformed},
		{"linear order below the block size", 33, 3, [][2]int{{0, 16}, {0, 4}, {0, 5}, {0, 2}, {0, 10}, {1, 1}}, nil},
		{"precision of 16 bits", 32, 16, [][2]int{{0, 8}, {15, 4}, {0, 5}}, ErrMalformed},
		{"negative shift", 32, 16, [][2]int{{0, 8}, {0, 4}, {16, 5}}, ErrMalformed},
		{"reserved coding method", 8, 16, [][2]int{{2, 2}}, ErrMalformed},
		{"block that the partitions do not divide", 8, 24, [][2]int{{0, 2}, {4, 4}}, ErrMalformed},
		{"more partitions than samples", 8, 16, [][2]int{{0, 2}, {5, 4}}, ErrMalformed},
		{"first partition smaller than the order", 10, 16, [][2]int{{0, 16}, {0, 2}, {4, 4}}, ErrMalformed},
		{"first partition with no residual", 9, 2, [][2]int{{0, 8}, {0, 2}, {1, 4}, {0, 4}, {0, 4}, {1, 1}}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var data flactest.Bits

			data.Unsigned(tt.kind, 7)
			data.Unsigned(0, 1)

			for _, field := range tt.fields {
				data.Unsigned(uint64(field[0]), field[1])
			}

			padded := append(data.Bytes(), make([]byte, 64)...)

			samples, _, err := decodeBytes(padded, len(padded), tt.size, 8)
			require.ErrorIs(t, err, tt.want)

			if tt.want == nil {
				assert.Equal(t, make([]int64, tt.size), samples)
			}
		})
	}
}

// TestWastedBits checks the most wasted bits a sample can have, and one more.
func TestWastedBits(t *testing.T) {
	t.Parallel()

	built := flactest.Subframe{
		Samples: []int64{-1 << 15, 0, -1 << 15}, Coefficients: nil, Partitions: nil,
		Type: flactest.Verbatim, BitDepth: 16, Wasted: 15, Precision: 0, Shift: 0,
	}
	data := flactest.Audio(built)

	samples, _, err := decodeBytes(data, len(data), 3, 16)
	require.NoError(t, err)
	assert.Equal(t, built.Samples, samples)

	_, _, err = decodeBytes(data, len(data), 3, 15)
	require.ErrorIs(t, err, ErrMalformed)
}

// TestWidest checks a prediction from the largest samples, coefficients and order, along with the
// lowest number a residual can hold.
func TestWidest(t *testing.T) {
	t.Parallel()

	built := flactest.Subframe{
		Samples: nil, Coefficients: nil,
		Partitions: []flactest.Partition{{Parameter: 28, Escaped: flactest.Unescaped}},
		Type:       flactest.Linear + 32, BitDepth: 33, Wasted: 0, Precision: 15, Shift: 15,
	}

	// The products of the 16 newest samples add up to 2^50. The older ones bring the sum down to
	// 2^36.
	for back := range 32 {
		coefficient := int64(-1 << 14)
		if back >= 16 {
			coefficient = 1<<14 - 1
		}

		built.Samples = append(built.Samples, -1<<32)
		built.Coefficients = append(built.Coefficients, coefficient)
	}

	built.Samples = append(built.Samples, -1<<31+1<<21)

	data := flactest.Audio(built)

	samples, _, err := decodeBytes(data, len(data), len(built.Samples), built.BitDepth)
	require.NoError(t, err)
	assert.Equal(t, built.Samples, samples)
}

// TestShort checks that every cut of a subframe is an error of the reader and not of the subframe.
func TestShort(t *testing.T) {
	t.Parallel()

	for seed := range uint64(200) {
		built := randomSubframe(rand.New(rand.NewPCG(seed, 1)))
		data := flactest.Audio(built)

		for cut := range min(len(data), 100) {
			_, _, err := decodeBytes(data[:cut], cut, len(built.Samples), built.BitDepth)
			require.ErrorIs(t, err, io.EOF, "seed %d cut to %d bytes", seed, cut)
		}
	}
}
