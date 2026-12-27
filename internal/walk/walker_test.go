// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestHere checks where the frame decoded last starts, and that the end of the stream leaves no such place.
func TestHere(t *testing.T) {
	t.Parallel()

	none := timeline.Nowhere()
	audio := flactest.FixedRecording(42, 2, seekFrames, seekBlock).From(0)

	for _, file := range [][]byte{audio, slices.Concat(audio, flactest.Noise(41, 1, seekBlock, 16).Frame(seekFrames))} {
		walker, err := startFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)
		require.NoError(t, seek(t.Context(), walker, 7*seekBlock+1))
		assert.Equal(t, timeline.Place{Offset: walker.Current(), Sample: 7 * seekBlock, Stream: walker.stream}, walker.Here())

		_, err = flactest.ReadAll(walker.Read, 1000)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, none, walker.Here())
	}
}

// TestVideoOffsets checks that the bytes between two places are those of the FLAC stream alone, and that they are the same
// after the walker has been elsewhere.
func TestVideoOffsets(t *testing.T) {
	t.Parallel()

	// Most of these frames go on in a second page, after one of the video.
	made := flactest.FixedRecording(303, 2, 40, 300)
	file := flactest.OggVideo(flactest.FixedInfo(300, 0), func(int, int) int { return 3000 }, made.Frames)

	walker, err := startFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	first := walker.Here()

	require.NoError(t, walker.Next(t.Context(), source.NoLimit))

	second := walker.Here()

	for number := 2; number < 40; number++ {
		require.NoError(t, walker.Next(t.Context(), source.NoLimit))

		size := int64(len(made.Part(0, number)))
		assert.Equal(t, size, walker.Here().Since(first), "%+v", number)
		assert.Equal(t, size+int64(len(made.Frames[number])), walker.Past().Since(first), "%+v", number)
	}

	assert.Equal(t, int64(len(made.Frames[0])), walker.Largest())

	walker.MoveTo(second)

	require.NoError(t, walker.Next(t.Context(), source.NoLimit))
	assert.Equal(t, second, walker.Here())
	assert.False(t, walker.resynced)
	assert.Equal(t, int64(len(made.Frames[0])+len(made.Frames[1])), walker.Past().Since(first))
}
