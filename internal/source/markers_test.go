// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestMarkers checks where a search stops at a marker. It goes past every marker after one that it has been told to pass,
// up to the next frame or move.
func TestMarkers(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(16, 0)
	size := int64(len(info))

	input, err := NewFile(t.Context(), bytes.NewReader(bytes.Repeat(info, 4)))
	require.NoError(t, err)

	// expect searches up to the next marker, which is where a stream starts.
	expect := func(want int64) {
		t.Helper()

		_, failure := input.FindHeader(t.Context(), NoLimit)
		require.ErrorIs(t, failure, ErrMarker)
		assert.Equal(t, want, input.Place().Offset)
	}

	expect(0)

	// Only a search that starts at the offset or after it stops.
	input.StopAtMarkers(1)
	input.Pass(1)
	expect(size)

	input.PassMarker()
	assert.True(t, input.AfterMarker())

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.EOF, err)

	input.MoveTo(timeline.Place{Offset: size, Sample: 0, Stream: 0})
	assert.False(t, input.AfterMarker())
	expect(size)

	input.PassMarker()
	input.FoundFrame()
	input.Pass(1)
	assert.False(t, input.AfterMarker())
	expect(2 * size)

	for _, end := range []func(){input.FoundMarker, input.Release} {
		input.StopAtMarkers(0)
		end()
		input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})

		_, err = input.FindHeader(t.Context(), NoLimit)
		require.Equal(t, io.EOF, err)
	}
}

// TestCopiesStart checks which markers have the same STREAMINFO after them. A read error is given, and the end of the
// stream inside the block is none.
func TestCopiesStart(t *testing.T) {
	t.Parallel()

	start := flactest.FixedInfo(80, 7)

	blocks, err := metadata.Read(bytes.NewReader(start))
	require.NoError(t, err)

	for name, tt := range map[string]struct {
		stream io.Reader
		want   bool
		err    error
	}{
		"a copy":           {iotest.OneByteReader(bytes.NewReader(start)), true, nil},
		"another stream":   {bytes.NewReader(flactest.FixedInfo(80, 8)), false, nil},
		"a cut block":      {bytes.NewReader(start[:len(start)-1]), false, nil},
		"a failing stream": {io.MultiReader(bytes.NewReader(start[:20]), iotest.ErrReader(flactest.ErrBroken)), false, flactest.ErrBroken},
	} {
		input := New(t.Context(), tt.stream)

		copies, failure := input.CopiesStart(blocks.StreamInfo)
		require.ErrorIs(t, failure, tt.err, name)
		assert.Equal(t, tt.want, copies, name)
		assert.Zero(t, input.Place().Offset, name)
	}
}
