// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestStream checks the marker, the block headers and that only the final block is the last one.
func TestStream(t *testing.T) {
	t.Parallel()

	stream := Stream(Block{Type: TypeApplication, Body: []byte("test")}, Block{Type: TypePadding, Body: []byte{0}})

	assert.Equal(t, "fLaC\x02\x00\x00\x04test\x81\x00\x00\x01\x00", string(stream))
}

// TestStreamInfoBytes checks where each field lands in the body.
func TestStreamInfoBytes(t *testing.T) {
	t.Parallel()

	info := StreamInfo{
		MinBlockSize: 0x1011, MaxBlockSize: 0x1213, MinFrameSize: 0x141516, MaxFrameSize: 0x171819,
		SampleRate: 0xabcde, Channels: 5, BitDepth: 0x1f, Samples: 0x123456789, MD5: [16]byte{1, 15: 2},
	}

	want := []byte{
		0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19,
		0xab, 0xcd, 0xeb, 0xf1, 0x23, 0x45, 0x67, 0x89,
		1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2,
	}

	assert.Equal(t, want, info.Bytes())
}

// TestInfo checks the blocks of each start of a stream, and what STREAMINFO says in it.
func TestInfo(t *testing.T) {
	t.Parallel()

	fixed := StreamInfo{SampleRate: 44100, MinBlockSize: 64, MaxBlockSize: 64, Channels: 1, BitDepth: 15}
	long, variable := fixed, StreamInfo{SampleRate: 96000, MinBlockSize: 16, MaxBlockSize: 65535, Channels: 5, BitDepth: 23}
	long.Samples = 900

	point := SeekPoint{Sample: 1, Offset: 2, BlockSize: 3}
	padding := Block{Type: TypePadding, Body: []byte{7}}

	// got is the start of a stream, and want holds its blocks.
	for name, test := range map[string]struct {
		got  []byte
		want []Block
	}{
		"fixed block size":    {FixedInfo(64, 900, padding), []Block{{Body: long.Bytes()}, padding}},
		"variable block size": {VariableInfo(96000, 6, 24, padding), []Block{{Body: variable.Bytes()}, padding}},
		"seek table": {
			FixedInfo(64, 0, SeekTable(point, point)),
			[]Block{{Body: fixed.Bytes()}, {Type: TypeSeekTable, Body: append(point.Bytes(), point.Bytes()...)}},
		},
		"embedded data": {
			Embedded([]byte("data"), []byte{7}),
			[]Block{{Body: fixed.Bytes()}, {Type: TypeApplication, Body: []byte("testdata")}, padding},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, Stream(test.want...), test.got)
		})
	}
}

// TestSeekPointBytes checks where each field lands in a seek point.
func TestSeekPointBytes(t *testing.T) {
	t.Parallel()

	want := []byte{0, 0, 0, 0, 0, 0, 1, 2, 0, 0, 0, 0, 0, 0, 3, 4, 5, 6}

	assert.Equal(t, want, SeekPoint{Sample: 0x102, Offset: 0x304, BlockSize: 0x506}.Bytes())
}

// TestID3v2Bytes checks a tag with a footer and one without.
func TestID3v2Bytes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "ID3\x04\x00\x00\x00\x00\x00\x02\x00\x00", string(ID3v2{Body: 2}.Bytes()))

	tag := ID3v2{Body: 0x81, Footer: true}.Bytes()

	assert.Len(t, tag, 10+0x81+10)
	assert.Equal(t, "ID3\x04\x00\x10\x00\x00\x01\x01", string(tag[:10]))
	assert.Equal(t, "3DI\x04\x00\x10\x00\x00\x01\x01", string(tag[len(tag)-10:]))
}
