// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestFindHidden checks seeks in a stream whose length counts frames in the metadata of the next one. They go on from its
// last frame, and nothing shows where the stream ends. Read and a seek then have to give them too.
func TestFindHidden(t *testing.T) {
	t.Parallel()

	const (
		size = 80
		last = 20
		all  = 23
	)

	first, second := flactest.FixedRecording(150, 2, all, size), flactest.FixedRecording(151, 2, 60, size)

	// The two STREAMINFO are the same, so the marker looks like one in a copy of the start.
	walker := checkLength(t, slices.Concat(
		flactest.FixedInfo(size, 0), first.Part(0, last), flactest.FixedInfo(size, 0, flactest.Block{
			Type: flactest.TypeApplication, Body: append([]byte("test"), first.From(last)...), Last: false,
		}), second.From(0),
	), all*size)

	requireAt(t, walker, first, 21*size, "hidden frame")

	require.NoError(t, Find(t.Context(), walker, all*size))

	got := make([]int32, 2*size)

	_, err := walker.Read(got)
	require.NoError(t, err)
	assert.Equal(t, second.Samples[:2*size], got)
}

// TestSeekUnseenStream checks seeks in a file where Measure has seen neither the foreign frames nor the start of another
// stream, since that one lacks its first frames. An index past the end of the first stream then leads into the other.
func TestSeekUnseenStream(t *testing.T) {
	t.Parallel()

	made, audio := strays{1200, 200, 40, 1040, 80}.parts()
	other := flactest.FixedRecording(162, 2, 3000, partBlock)
	info := flactest.FixedInfo(partBlock, 0)

	file := slices.Concat(info, slices.Concat(audio...), flactest.FixedInfo(partBlock, 7), other.From(1300))

	walker := checkLength(t, file, 3000*partBlock, "Measure has seen the other stream")
	require.Empty(t, walker.Parts, "Measure has seen them")

	for _, number := range []int64{266, 100, 1199, 700, 250} {
		requireAt(t, walker, made, number*partBlock+9, "first stream")
	}

	require.NotEmpty(t, walker.Parts)

	for _, number := range []int64{1300, 2999, 2000} {
		requireAt(t, walker, other, number*partBlock+9, "other stream")
	}
}
