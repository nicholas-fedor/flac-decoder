// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// maxBytewise is the size of the largest stream that the fuzz target also reads one byte at a time.
const maxBytewise = 1 << 12

// FuzzRead checks that any stream decodes to its end in whole groups of samples within the bit
// depth, and to the same samples when it comes one byte at a time.
//
// The seed corpus holds the fixtures and small streams with stereo, junk, damage and a change of
// format.
func FuzzRead(f *testing.F) {
	names, err := filepath.Glob("testdata/*.flac")
	require.NoError(f, err)
	require.NotEmpty(f, names)

	for _, name := range names {
		data, err := os.ReadFile(name)
		require.NoError(f, err)
		f.Add(data)
	}

	first, second := noise(1, 2, 20, 16), noise(2, 2, 30, 16)

	f.Add(slices.Concat(streamInfo(44100, 2, 16), first.stored(flactest.LeftSide).frame(0),
		second.stored(flactest.SideRight).frame(1), first.stored(flactest.MidSide).frame(2)))
	f.Add(slices.Concat(first.frame(0), []byte("\xff\xf8junk"), second.frame(1)[:50], first.frame(2)))
	f.Add(slices.Concat(first.frame(0), noise(3, 1, 20, 24).frame(1)))

	f.Fuzz(func(t *testing.T, stream []byte) {
		decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
		if err != nil {
			require.Nil(t, decoder)

			return
		}

		info := decoder.Info()
		require.Positive(t, info.Channels)

		samples, end := readAll(t, decoder, 4096*info.Channels)
		require.True(t, errors.Is(end, io.EOF) || errors.Is(end, io.ErrUnexpectedEOF), "%v", end)
		assert.Zero(t, len(samples)%info.Channels)

		limit := int64(1) << (info.BitDepth - 1)
		for _, sample := range samples {
			require.True(t, int64(sample) >= -limit && int64(sample) < limit, "%d at %d bits", sample, info.BitDepth)
		}

		if len(stream) > maxBytewise {
			return
		}

		decoder, err = OpenStream(t.Context(), iotest.OneByteReader(bytes.NewReader(stream)))
		require.NoError(t, err)
		assert.Equal(t, info, decoder.Info())

		again, endAgain := readAll(t, decoder, info.Channels)
		assert.Equal(t, end, endAgain)
		assert.Equal(t, samples, again)
	})
}
