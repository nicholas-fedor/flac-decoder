// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestLenHeaders checks that the file does not move back for each frame when no two numbers in a row show what they
// count.
func TestLenHeaders(t *testing.T) {
	t.Parallel()

	const frames = 2000

	made := &flactest.Recording{Frames: nil, Samples: nil}
	for at := range uint64(frames) {
		part := flactest.Noise(at, 1, 16, 8)
		made.Add(part, part.Header(17*at))
	}

	_, err := Open(t.Context(), &flactest.BrittleFile{Reader: bytes.NewReader(made.From(0)), Reads: frames, Seeks: 20})
	require.NoError(t, err)
}

// TestOpenDamagedLink checks a file with two streams, the first of which has no whole page with audio. Open still finds
// where the second one starts, so Read plays both. It also does when nothing is left of the audio of the first one.
func TestOpenDamagedLink(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(27, 2, 6, 40), flactest.FixedRecording(28, 2, 6, 40)
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(40, 0), first.Frames...)
	next := flactest.OggStream{Segments: 255, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(40, 0), later.Frames...)

	pages[1][0] ^= 1

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages, next)...)))
	require.NoError(t, err)

	got := play(decoder)
	assert.Equal(t, slices.Concat(first.Samples, later.Samples), got.samples)
	assert.Equal(t, int64(len(first.Samples)/2), got.length)

	clear(pages[1])

	decoder, err = Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages, next)...)))
	require.NoError(t, err)
	assert.Equal(t, later.Samples, play(decoder).samples)
}
