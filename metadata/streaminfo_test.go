// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestParseStreamInfo covers typical values, the largest value of every field and the smallest.
func TestParseStreamInfo(t *testing.T) {
	t.Parallel()

	// info holds the stored values. Those for the channels and the bit depth are one less than what they stand for.
	tests := []struct {
		name string
		info flactest.StreamInfo
		want StreamInfo
	}{
		{
			name: "typical",
			info: flactest.StreamInfo{
				MinBlockSize: 4096, MaxBlockSize: 4608, MinFrameSize: 11, MaxFrameSize: 70000,
				SampleRate: 44100, Channels: 1, BitDepth: 15, Samples: 1000000, MD5: [16]byte{1, 15: 2},
			},
			want: StreamInfo{
				MinBlockSize: 4096, MaxBlockSize: 4608, MinFrameSize: 11, MaxFrameSize: 70000,
				SampleRate: 44100, Channels: 2, BitDepth: 16, Samples: 1000000, MD5: [16]byte{1, 15: 2},
			},
		},
		{
			name: "largest",
			info: flactest.StreamInfo{
				MinBlockSize: 65535, MaxBlockSize: 65535, MinFrameSize: 1<<24 - 1, MaxFrameSize: 1<<24 - 1,
				SampleRate: 1<<20 - 1, Channels: 7, BitDepth: 31, Samples: 1<<36 - 1,
			},
			want: StreamInfo{
				MinBlockSize: 65535, MaxBlockSize: 65535, MinFrameSize: 1<<24 - 1, MaxFrameSize: 1<<24 - 1,
				SampleRate: 1<<20 - 1, Channels: 8, BitDepth: 32, Samples: 1<<36 - 1,
			},
		},
		{name: "zeros", info: flactest.StreamInfo{}, want: StreamInfo{Channels: 1, BitDepth: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			info, err := ParseStreamInfo(append(tt.info.Bytes(), 0xff))

			require.NoError(t, err)
			assert.Equal(t, tt.want, info)
		})
	}
}

// TestParseStreamInfoMalformed checks that a body one byte short is malformed.
func TestParseStreamInfoMalformed(t *testing.T) {
	t.Parallel()

	info, err := ParseStreamInfo(flactest.StreamInfo{Channels: 1}.Bytes()[:33])

	require.ErrorIs(t, err, ErrMalformed)
	assert.Zero(t, info)
}
