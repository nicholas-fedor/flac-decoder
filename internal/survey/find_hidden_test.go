// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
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
	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(
		flactest.FixedInfo(size, 0), first.Part(0, last), flactest.FixedInfo(size, 0, flactest.Block{
			Type: flactest.TypeApplication, Body: append([]byte("test"), first.From(last)...), Last: false,
		}), second.From(0),
	)))
	require.NoError(t, err)
	require.Equal(t, int64(all*size), walker.Position.Limit.Sample)

	requireAt(t, walker, first, 21*size, "hidden frame")

	require.NoError(t, Find(t.Context(), walker, all*size))

	got := make([]int32, 2*size)

	_, err = walker.Read(got)
	require.NoError(t, err)
	assert.Equal(t, second.Samples[:2*size], got)
}
