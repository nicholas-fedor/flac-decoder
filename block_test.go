// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/subframe"
)

// decodeBlock decodes a frame of a bit depth into a new block.
func decodeBlock(t *testing.T, data []byte, bitDepth int) (*block, error) {
	t.Helper()

	header, err := frame.Parse(data)
	require.NoError(t, err)

	// A header cannot give every bit depth.
	header.BitDepth = bitDepth

	reader := new(bits.Reader)
	reader.Reset(data, header.Size, newSource(bytes.NewReader(nil)))

	decoded := new(block)

	err = decoded.decode(reader, header)
	if err != nil {
		return nil, err
	}

	return decoded, nil
}

// TestStereo checks that each way to store two channels gives them back, at every bit depth.
//
// The samples are noise, so the side channel uses all of its bits.
func TestStereo(t *testing.T) {
	t.Parallel()

	for _, layout := range []byte{flactest.Stereo, flactest.LeftSide, flactest.SideRight, flactest.MidSide} {
		for bitDepth := 4; bitDepth <= 32; bitDepth++ {
			t.Run(fmt.Sprintf("layout %d at %d bits", layout, bitDepth), func(t *testing.T) {
				t.Parallel()

				made := flactest.Noise(uint64(bitDepth), 2, 500, bitDepth).Stored(layout)
				limit := int64(1) << (bitDepth - 1)

				// The widest differences.
				copy(made.Channels[0], []int64{limit - 1, -limit, limit - 1, -limit})
				copy(made.Channels[1], []int64{-limit, limit - 1, limit - 1, -limit})

				decoded, err := decodeBlock(t, made.Frame(0), bitDepth)
				require.NoError(t, err)
				assert.Equal(t, made.Channels, decoded.channels)
			})
		}
	}
}

// TestRange checks that a sample outside the bit depth is an error, though its subframe can hold it.
func TestRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		left, right int64
		want        error
	}{
		{"highest", 127, -128, nil},
		{"above", 128, 0, errOutOfRange},
		{"below", -129, 0, errOutOfRange},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The right channel is stored as it is, and the left one as a difference of 9 bits.
			made := flactest.Samples{Channels: [][]int64{{tt.left}, {tt.right}}, Layout: flactest.SideRight, BitDepth: 8}

			_, err := decodeBlock(t, made.Frame(0), 8)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// TestFits checks a sample outside the bit depth at each place of a block, on either side of the range.
func TestFits(t *testing.T) {
	t.Parallel()

	for size := range 10 {
		samples := make([]int64, size)
		assert.True(t, fits(samples, 8))

		for at := range samples {
			for _, sample := range []int64{-128, 127} {
				samples[at] = sample
				assert.True(t, fits(samples, 8), "sample %d of %d is %d", at, size, sample)
			}

			for _, sample := range []int64{-129, 128, -1 << 63, 1<<63 - 1} {
				samples[at] = sample
				assert.False(t, fits(samples, 8), "sample %d of %d is %d", at, size, sample)
			}

			samples[at] = 0
		}
	}
}

// TestDecodeErrors checks that a damaged subframe and a frame cut short give their own errors.
func TestDecodeErrors(t *testing.T) {
	t.Parallel()

	whole := flactest.Noise(1, 2, 20, 16).Frame(0)

	_, err := decodeBlock(t, whole[:len(whole)-10], 16)
	require.ErrorIs(t, err, io.EOF)

	// The reserved bit of the first subframe.
	whole[len(whole)-2-2*(1+2*20)] |= 0x80

	_, err = decodeBlock(t, whole, 16)
	require.ErrorIs(t, err, subframe.ErrMalformed)
}

// TestInterleave checks the order of the samples, and that a block given in parts gives all of them.
func TestInterleave(t *testing.T) {
	t.Parallel()

	made := flactest.Noise(3, 3, 10, 16)

	decoded, err := decodeBlock(t, made.Frame(0), 16)
	require.NoError(t, err)

	got := make([]int32, 0, 30)

	for _, size := range []int{3, 11, 5, 100} {
		dst := make([]int32, size)
		got = append(got, dst[:decoded.interleave(dst, 3)]...)
	}

	assert.Equal(t, made.Interleaved(), got)
	assert.Zero(t, decoded.left())
	assert.Zero(t, decoded.interleave(make([]int32, 3), 3))
}

// TestSilent checks that only a block with one value in every channel is silent.
func TestSilent(t *testing.T) {
	t.Parallel()

	still, loud := []int64{7, 7, 7}, []int64{0, 0, 1}

	for name, test := range map[string]struct {
		channels [][]int64
		want     bool
	}{
		"one value in each channel": {[][]int64{still, {0, 0, 0}}, true},
		"audio in the first one":    {[][]int64{loud, still}, false},
		"audio in the second one":   {[][]int64{still, loud}, false},
	} {
		assert.Equal(t, test.want, (&block{channels: test.channels}).silent(), name)
	}
}

// TestDrop checks that a dropped block has nothing left.
func TestDrop(t *testing.T) {
	t.Parallel()

	decoded, err := decodeBlock(t, flactest.Noise(4, 2, 10, 16).Frame(0), 16)
	require.NoError(t, err)
	assert.Equal(t, int64(10), decoded.left())

	decoded.drop()
	assert.Zero(t, decoded.left())
}
