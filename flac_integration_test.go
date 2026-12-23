// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// fixtures maps each file to its format. The reference encoder wrote their audio.
var fixtures = map[string]flac.Info{
	"mono-8.flac":          {SampleRate: 22050, Channels: 1, BitDepth: 8},
	"order-32.flac":        {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16.flac":       {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16-ffmpeg.oga": {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16-flac.oga":   {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-24.flac":       {SampleRate: 96000, Channels: 2, BitDepth: 24},
	"stereo-32.flac":       {SampleRate: 48000, Channels: 2, BitDepth: 32},
	"surround-16.flac":     {SampleRate: 48000, Channels: 6, BitDepth: 16},
}

// TestFixtures decodes each file to the MD5 that the encoder computed, once as a file and once as a
// stream that comes in small pieces.
func TestFixtures(t *testing.T) {
	t.Parallel()

	for name, info := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, err := os.Open(filepath.Join("testdata", name))
			require.NoError(t, err)

			defer file.Close()

			blocks, err := metadata.Read(file)
			require.NoError(t, err)

			decoder, err := flac.Open(t.Context(), file)
			require.NoError(t, err)
			assert.Equal(t, info, decoder.Info())

			sum, count, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
			require.NoError(t, err)
			assert.Equal(t, blocks.StreamInfo.MD5, sum)
			assert.Equal(t, blocks.StreamInfo.Samples, count)

			_, err = file.Seek(0, io.SeekStart)
			require.NoError(t, err)

			decoder, err = flac.OpenStream(t.Context(), iotest.HalfReader(file))
			require.NoError(t, err)

			sum, _, err = flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
			require.NoError(t, err)
			assert.Equal(t, blocks.StreamInfo.MD5, sum)
			assert.Zero(t, decoder.Stats().Resyncs)
		})
	}
}

// TestFixtureSeeks seeks through each file, which holds a seek table of the reference encoder or none,
// and compares the samples with those of a whole decode.
func TestFixtureSeeks(t *testing.T) {
	t.Parallel()

	for name, info := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, err := os.Open(filepath.Join("testdata", name))
			require.NoError(t, err)

			defer file.Close()

			decoder, err := flac.Open(t.Context(), file)
			require.NoError(t, err)

			length, known := decoder.Len()
			require.True(t, known)

			whole := make([]int32, length*int64(info.Channels))

			read, err := decoder.Read(whole)
			require.NoError(t, err)
			require.Len(t, whole, read)

			for target := length; target >= 0; target -= length / 23 {
				require.NoError(t, decoder.Seek(t.Context(), target))
				assert.Equal(t, target, decoder.Position())

				rest := whole[target*int64(info.Channels):]
				got := make([]int32, min(len(rest), 5000*info.Channels))

				_, err = decoder.Read(got)
				if len(got) > 0 {
					require.NoError(t, err)
				}

				assert.Equal(t, rest[:len(got)], got)
			}
		})
	}
}
