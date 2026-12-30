// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// Headers that the tests share.
var (
	// cdHead is a header of 4096 samples of 16-bit stereo at 44.1 kHz.
	cdHead = flactest.Header{
		BlockSize: flactest.BlockSize4096, SampleRate: flactest.SampleRate44100, Channels: flactest.Stereo,
		BitDepth: flactest.BitDepth16,
	}
	// largestHead is a header of the largest size.
	largestHead = flactest.Header{
		Number: 1 << 35, BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRateHertz,
		Stored: []byte{1, 2, 3, 4}, Variable: true,
	}
)

// TestParse covers headers of each layout.
func TestParse(t *testing.T) {
	t.Parallel()

	// head is what the header holds, and want is what Parse gives for it.
	tests := []struct {
		name string
		head flactest.Header
		want Header
	}{
		{
			name: "fixed block size",
			head: cdHead,
			want: Header{
				SampleRate: 44100, BlockSize: 4096, Channels: 2, BitDepth: 16, Size: 6, Decorrelation: Independent,
			},
		},
		{
			name: "variable block size with stored values",
			head: flactest.Header{
				Number: 1<<36 - 1, BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRateTens,
				Channels: flactest.MidSide, BitDepth: 6, Stored: []byte{0x34, 0x8f, 0x96, 0x00}, Variable: true,
			},
			want: Header{
				Number: 1<<36 - 1, SampleRate: 384000, BlockSize: 13456, Channels: 2, BitDepth: 24,
				Size: MaxHeaderSize, Decorrelation: MidSide, Variable: true,
			},
		},
		{
			name: "values left to STREAMINFO",
			head: flactest.Header{BlockSize: flactest.BlockSize4096, Channels: flactest.Mono},
			want: Header{BlockSize: 4096, Channels: 1, Size: 6, Decorrelation: Independent},
		},
		{
			name: "highest frame number",
			head: flactest.Header{Number: 1<<31 - 1, BlockSize: flactest.BlockSize4096, SampleRate: 1},
			want: Header{
				Number: 1<<31 - 1, SampleRate: 88200, BlockSize: 4096, Channels: 1, Size: 11, Decorrelation: Independent,
			},
		},
		{
			name: "sample number of an old stream",
			head: flactest.Header{Number: 1<<36 - 1, BlockSize: flactest.BlockSize4096, SampleRate: 1},
			want: Header{
				Number: 1<<36 - 1, SampleRate: 88200, BlockSize: 4096, Channels: 1, Size: 12, Decorrelation: Independent,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			head, err := Parse(append(tt.head.Bytes(), 0xff, 0xff))

			require.NoError(t, err)
			assert.Equal(t, tt.want, head)
		})
	}
}

// TestParseBlockSize covers every value of the block size bits, and the ends of the stored sizes.
func TestParseBlockSize(t *testing.T) {
	t.Parallel()

	// bits is the code in the header, and stored holds the bytes of a stored size. want is 0 when the size is not
	// valid.
	tests := []struct {
		bits   byte
		stored []byte
		want   int
	}{
		{0, nil, 0},
		{1, nil, 192},
		{2, nil, 576},
		{3, nil, 1152},
		{4, nil, 2304},
		{5, nil, 4608},
		{6, []byte{0x00}, 1},
		{6, []byte{0xff}, 256},
		{7, []byte{0x00, 0x00}, 1},
		{7, []byte{0xff, 0xfe}, MaxBlockSize},
		{7, []byte{0xff, 0xff}, 0},
		{8, nil, 256},
		{9, nil, 512},
		{10, nil, 1024},
		{11, nil, 2048},
		{12, nil, 4096},
		{13, nil, 8192},
		{14, nil, 16384},
		{15, nil, 32768},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("bits %d, stored % x", tt.bits, tt.stored), func(t *testing.T) {
			t.Parallel()

			head, err := Parse(flactest.Header{BlockSize: tt.bits, Stored: tt.stored, SampleRate: 1}.Bytes())
			assert.Equal(t, tt.want, head.BlockSize)

			if tt.want == 0 {
				assert.ErrorIs(t, err, ErrNoHeader)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestParseSampleRate covers every value of the sample rate bits, with a stored block size before a
// stored sample rate.
func TestParseSampleRate(t *testing.T) {
	t.Parallel()

	// bits is the code in the header, and stored holds the bytes of a stored rate. want is 0 when the header gives
	// none.
	tests := []struct {
		bits   byte
		stored []byte
		want   int
	}{
		{0, nil, 0},
		{1, nil, 88200},
		{2, nil, 176400},
		{3, nil, 192000},
		{4, nil, 8000},
		{5, nil, 16000},
		{6, nil, 22050},
		{7, nil, 24000},
		{8, nil, 32000},
		{9, nil, 44100},
		{10, nil, 48000},
		{11, nil, 96000},
		{12, []byte{39}, 39000},
		{12, []byte{255}, 255000},
		{13, []byte{0x8a, 0x8b}, 35467},
		{13, []byte{0x00, 0x00}, 0},
		{14, []byte{0xff, 0xff}, 655350},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("bits %d, stored % x", tt.bits, tt.stored), func(t *testing.T) {
			t.Parallel()

			head, err := Parse(flactest.Header{
				BlockSize: flactest.BlockSize8, SampleRate: tt.bits, Stored: append([]byte{99}, tt.stored...),
			}.Bytes())

			require.NoError(t, err)
			assert.Equal(t, tt.want, head.SampleRate)
			assert.Equal(t, 100, head.BlockSize)
		})
	}
}

// TestParseChannels covers every value of the channels bits.
func TestParseChannels(t *testing.T) {
	t.Parallel()

	for bits := range byte(8) {
		head, err := Parse(flactest.Header{BlockSize: 1, SampleRate: 1, Channels: bits}.Bytes())

		require.NoError(t, err)
		assert.Equal(t, int(bits)+1, head.Channels)
		assert.Equal(t, Independent, head.Decorrelation)
	}

	for bits, want := range map[byte]Decorrelation{
		flactest.LeftSide: LeftSide, flactest.SideRight: SideRight, flactest.MidSide: MidSide,
	} {
		head, err := Parse(flactest.Header{BlockSize: 1, SampleRate: 1, Channels: bits}.Bytes())

		require.NoError(t, err)
		assert.Equal(t, 2, head.Channels)
		assert.Equal(t, want, head.Decorrelation)
	}
}

// TestParseBitDepth covers every value of the bit depth bits but the reserved one.
func TestParseBitDepth(t *testing.T) {
	t.Parallel()

	for bits, want := range map[byte]int{0: 0, 1: 8, 2: 12, 4: 16, 5: 20, 6: 24, 7: 32} {
		head, err := Parse(flactest.Header{BlockSize: 1, SampleRate: 1, BitDepth: bits}.Bytes())

		require.NoError(t, err)
		assert.Equal(t, want, head.BitDepth)
	}
}

// TestParseInvalid covers a wrong sync code, each reserved and forbidden value, a frame number too
// large and a wrong CRC-8.
func TestParseInvalid(t *testing.T) {
	t.Parallel()

	reservedBit := []byte{0xff, 0xf8, 0xc9, 0x19, 0x00, flactest.CRC8([]byte{0xff, 0xf8, 0xc9, 0x19, 0x00})}
	wrongCRC := cdHead.Bytes()
	wrongCRC[len(wrongCRC)-1] ^= 1

	// The headers with a reserved or forbidden value have a valid CRC-8, so only that value makes them fail.
	tests := []struct {
		name string
		head []byte
	}{
		{"wrong first byte", []byte{0xfe, 0xf8, 0xc9, 0x18, 0x00, 0x00}},
		{"wrong second byte", []byte{0xff, 0xfa, 0xc9, 0x18, 0x00, 0x00}},
		{"MPEG audio header", []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00}},
		{"reserved block size", flactest.Header{BlockSize: 0, SampleRate: 9}.Bytes()},
		{"forbidden sample rate", flactest.Header{BlockSize: 12, SampleRate: 15}.Bytes()},
		{"reserved channels", flactest.Header{BlockSize: 12, SampleRate: 9, Channels: 11}.Bytes()},
		{"reserved bit depth", flactest.Header{BlockSize: 12, SampleRate: 9, BitDepth: 3}.Bytes()},
		{"reserved bit", reservedBit},
		{"wrong CRC", wrongCRC},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			head, err := Parse(tt.head)

			require.ErrorIs(t, err, ErrNoHeader)
			assert.Zero(t, head)
		})
	}
}

// TestParseShort checks that every cut of a valid header is short, and that a cut of an invalid one
// is not.
func TestParseShort(t *testing.T) {
	t.Parallel()

	whole := largestHead.Bytes()

	require.Len(t, whole, MaxHeaderSize)

	for cut := range whole {
		_, err := Parse(whole[:cut])
		require.ErrorIs(t, err, ErrShortHeader, "cut to %d bytes", cut)
	}

	for _, head := range [][]byte{{0x00}, {0xff, 0x00}, {0xff, 0xf8, 0x0f}, {0xff, 0xf8, 0xc9, 0xf0}} {
		_, err := Parse(head)
		assert.ErrorIs(t, err, ErrNoHeader, "% x", head)
	}
}

// TestFirstSample checks coded numbers that count frames and ones that count samples. A number above 31
// bits counts samples even when the header does not say so.
func TestFirstSample(t *testing.T) {
	t.Parallel()

	fixed := Header{Number: 1<<31 - 1, BlockSize: 100}
	old := Header{Number: 1 << 31, BlockSize: 100}
	variable := Header{Number: 1<<36 - 1, BlockSize: 100, Variable: true}

	assert.Equal(t, int64(1<<31-1)*4096, fixed.FirstSample(4096))
	assert.Equal(t, int64(1<<31), old.FirstSample(4096))
	assert.Equal(t, int64(1<<36-1), variable.FirstSample(4096))
}
