// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package block

import (
	"encoding/binary"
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
func decodeBlock(t *testing.T, data []byte, bitDepth int) (*Block, error) {
	t.Helper()

	header, err := frame.Parse(data)
	require.NoError(t, err)

	// A header cannot give every bit depth.
	header.BitDepth = bitDepth

	reader := new(bits.Reader)
	reader.Reset(data, header.Size, new(flactest.Source))

	decoded := new(Block)

	err = decoded.Decode(reader, header)
	if err != nil {
		return nil, err
	}

	return decoded, nil
}

// TestRange checks that a sample outside the bit depth is an error, though its subframe can hold it.
func TestRange(t *testing.T) {
	t.Parallel()

	// want is nil for a block whose samples all fit.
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

// TestDecodeErrors checks that a damaged subframe, a frame cut short and a wrong CRC-16 give their own errors.
func TestDecodeErrors(t *testing.T) {
	t.Parallel()

	whole := flactest.Noise(1, 2, 20, 16).Frame(0)

	_, err := decodeBlock(t, whole[:len(whole)-10], 16)
	require.ErrorIs(t, err, io.EOF)

	// The reserved bit of the first subframe.
	whole[len(whole)-2-2*(1+2*20)] |= 0x80

	_, err = decodeBlock(t, whole, 16)
	require.ErrorIs(t, err, subframe.ErrMalformed)

	whole = flactest.Noise(1, 2, 20, 16).Frame(0)
	for _, cut := range []int{1, 2} {
		_, err = decodeBlock(t, whole[:len(whole)-cut], 16)
		require.ErrorIs(t, err, io.EOF, "%d bytes of the CRC-16 are gone", cut)
	}

	whole[len(whole)-1]++

	_, err = decodeBlock(t, whole, 16)
	require.ErrorIs(t, err, errChecksum)
}

// TestDecodeAgain checks that a frame that fails leaves nothing of the one before it, and that its CRC-16 only counts
// once it has been read.
func TestDecodeAgain(t *testing.T) {
	t.Parallel()

	good, bad := flactest.Noise(6, 2, 20, 16).Frame(0), flactest.Noise(7, 2, 20, 16).Frame(0)
	bad[len(bad)-1]++

	header, err := frame.Parse(good)
	require.NoError(t, err)

	unknown := header
	unknown.BitDepth = 0

	// crc is the frame whose CRC-16 Checksum gives after the decode.
	for name, test := range map[string]struct {
		data   []byte
		header frame.Header
		want   error
		crc    []byte
	}{
		"a wrong CRC-16":  {bad, header, errChecksum, bad},
		"no bit depth":    {good, unknown, errNoBitDepth, good},
		"a cut frame":     {bad[:len(bad)-10], header, io.EOF, good},
		"the whole frame": {good, header, nil, good},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoded, err := decodeBlock(t, good, 16)
			require.NoError(t, err)

			decoded.Silence = 5

			reader := new(bits.Reader)
			reader.Reset(test.data, header.Size, new(flactest.Source))
			require.ErrorIs(t, decoded.Decode(reader, test.header), test.want)

			assert.Equal(t, test.want == nil, decoded.HasFrame())
			assert.Zero(t, decoded.Silence)
			assert.Equal(t, int(binary.BigEndian.Uint16(test.crc[len(test.crc)-2:])), decoded.Checksum())
		})
	}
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
		got = append(got, dst[:decoded.Interleave(dst, 3)]...)
	}

	assert.Equal(t, made.Interleaved(), got)
	assert.Zero(t, decoded.Left())
	assert.Zero(t, decoded.Interleave(make([]int32, 3), 3))
}

// TestSilent checks that only a block with one value in every channel is silent.
func TestSilent(t *testing.T) {
	t.Parallel()

	still, loud := []int64{7, 7, 7}, []int64{0, 0, 1}

	// Each case has the samples of two channels.
	for name, test := range map[string]struct {
		channels [][]int64
		want     bool
	}{
		"one value in each channel": {[][]int64{still, {0, 0, 0}}, true},
		"audio in the first one":    {[][]int64{loud, still}, false},
		"audio in the second one":   {[][]int64{still, loud}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, (&Block{channels: test.channels}).Silent())
		})
	}
}

// TestSilence checks that the silence comes before the samples of the frame, and that a skip goes over both.
func TestSilence(t *testing.T) {
	t.Parallel()

	made := flactest.Noise(5, 2, 10, 16)

	for skipped := range int64(16) {
		decoded, err := decodeBlock(t, made.Frame(0), 16)
		require.NoError(t, err)

		decoded.Silence = 5
		decoded.Skip(skipped)
		assert.Equal(t, 15-skipped, decoded.Left())
		assert.Equal(t, skipped < 15, decoded.HasFrame(), "%d left out", skipped)

		got := make([]int32, 0, 30)

		for buffer := make([]int32, 8); decoded.Left() > 0; {
			got = append(got, buffer[:decoded.Interleave(buffer, 2)]...)
		}

		want := append(make([]int32, 5*2), made.Interleaved()...)
		assert.Equal(t, want[2*skipped:], got, "%d left out", skipped)
		assert.False(t, decoded.HasFrame(), "all samples are given")
	}
}

// TestSilenceAlone checks a block with silence and no frame.
func TestSilenceAlone(t *testing.T) {
	t.Parallel()

	alone := Block{Silence: 3}
	buffer := []int32{1, 1, 1, 1, 1, 1, 1, 1}

	assert.False(t, alone.HasFrame())
	assert.Equal(t, int64(3), alone.Left())
	assert.Equal(t, 6, alone.Interleave(buffer, 2))
	assert.Equal(t, []int32{0, 0, 0, 0, 0, 0, 1, 1}, buffer)
	assert.Zero(t, alone.Left())
}

// TestDrop checks that a dropped block has nothing left.
func TestDrop(t *testing.T) {
	t.Parallel()

	decoded, err := decodeBlock(t, flactest.Noise(4, 2, 10, 16).Frame(0), 16)
	require.NoError(t, err)
	assert.Equal(t, int64(10), decoded.Left())

	decoded.Silence = 5
	decoded.Drop()
	assert.Zero(t, decoded.Left())
	assert.False(t, decoded.HasFrame())
}
