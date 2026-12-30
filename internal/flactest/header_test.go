// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestHeaderBytes checks where each field lands in the bytes of a header.
func TestHeaderBytes(t *testing.T) {
	t.Parallel()

	// want lacks the CRC-8 at the end of the header.
	tests := []struct {
		name   string
		header Header
		want   []byte
	}{
		{
			name:   "every code in the header",
			header: Header{BlockSize: BlockSize4096, SampleRate: SampleRate44100, Channels: MidSide, BitDepth: BitDepth16},
			want:   []byte{0xff, 0xf8, 0xc9, 0xa8, 0x00},
		},
		{
			name: "stored block size and sample rate",
			header: Header{
				BlockSize: BlockSize16, SampleRate: SampleRateKilohertz, Channels: Mono, BitDepth: 1,
				Number: 0x80, Stored: []byte{0x12, 0x34, 0x30}, Variable: true,
			},
			want: []byte{0xff, 0xf9, 0x7c, 0x02, 0xc2, 0x80, 0x12, 0x34, 0x30},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, append(tt.want, CRC8(tt.want)), tt.header.Bytes())
		})
	}
}

// TestLongHeader checks the block size and the channels of the header.
func TestLongHeader(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []byte{0xff, 0xf8, 0x79, 0x78, 0x05, 0xff, 0xfe}, LongHeader(5).Bytes()[:7])
}

// TestLongStart checks that one byte follows the header.
func TestLongStart(t *testing.T) {
	t.Parallel()

	assert.Equal(t, append(LongHeader(5).Bytes(), 0x02), LongStart(5))
}

// TestFrame checks that a frame holds its header, its audio and a CRC-16 of both.
func TestFrame(t *testing.T) {
	t.Parallel()

	header := Header{BlockSize: BlockSize4096, SampleRate: SampleRate44100, BitDepth: BitDepth16}
	frame := header.Frame([]byte{1, 2, 3})
	body := append(header.Bytes(), 1, 2, 3)

	assert.Equal(t, body, frame[:len(frame)-2])
	assert.Zero(t, CRC16(frame))
}

// TestCodedNumber checks the lowest and the highest number of each size.
func TestCodedNumber(t *testing.T) {
	t.Parallel()

	// want holds the bytes of the number.
	tests := []struct {
		number uint64
		want   []byte
	}{
		{0, []byte{0x00}},
		{0x7f, []byte{0x7f}},
		{0x80, []byte{0xc2, 0x80}},
		{0x7ff, []byte{0xdf, 0xbf}},
		{0x800, []byte{0xe0, 0xa0, 0x80}},
		{0xffff, []byte{0xef, 0xbf, 0xbf}},
		{0x10000, []byte{0xf0, 0x90, 0x80, 0x80}},
		{0x1fffff, []byte{0xf7, 0xbf, 0xbf, 0xbf}},
		{0x200000, []byte{0xf8, 0x88, 0x80, 0x80, 0x80}},
		{0x3ffffff, []byte{0xfb, 0xbf, 0xbf, 0xbf, 0xbf}},
		{0x4000000, []byte{0xfc, 0x84, 0x80, 0x80, 0x80, 0x80}},
		{0x7fffffff, []byte{0xfd, 0xbf, 0xbf, 0xbf, 0xbf, 0xbf}},
		{0x80000000, []byte{0xfe, 0x82, 0x80, 0x80, 0x80, 0x80, 0x80}},
		{0xfffffffff, []byte{0xfe, 0xbf, 0xbf, 0xbf, 0xbf, 0xbf, 0xbf}},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%#x", tt.number), func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, CodedNumber(tt.number))
		})
	}
}
