// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// video is the page of a video.
var video = flactest.OggPacket(flactest.OtherSerial, 0, "video") //nolint:gochecknoglobals // It never changes.

// filmed returns the pages of a FLAC stream with two of a video before the third one, and the place in the file of each
// byte of the stream.
func filmed() ([][]byte, []int) {
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(16, 0), pattern(300), pattern(200))
	places := flactest.OggPlaces(pages)

	for at := range places {
		if places[at] >= len(pages[0])+len(pages[1]) {
			places[at] += 2 * len(video)
		}
	}

	return slices.Insert(pages, 2, video, video), places
}

// drain passes over everything up to the end of the file.
func drain(input *Source) {
	for input.fill(NoLimit) == nil {
		input.Pass(len(input.Bytes()))
	}
}

// openPages returns a source for an Ogg file that has gone into its first page.
func openPages(t *testing.T, pages ...[]byte) *Source {
	t.Helper()

	input, err := NewFile(t.Context(), bytes.NewReader(slices.Concat(pages...)))
	require.NoError(t, err)
	require.NoError(t, input.fill(NoLimit))
	input.Release(0)
	input.Unwrap(nil)

	return input
}

// TestStreamAt checks that an offset in the file gives the one in the FLAC stream, wherever the source is. The pages of
// a video lie between those of the stream.
func TestStreamAt(t *testing.T) {
	t.Parallel()

	const skipped = 40

	pages, places := filmed()
	input := openPages(t, pages...)
	first := timeline.Place{Offset: int64(places[skipped]), Sample: 0, Stream: 7}

	// Every other call has to go back.
	for _, at := range []int{skipped, len(places) - 1, skipped + 1, 300, 299, 400} {
		got, err := input.StreamAt(int64(places[at]), first)
		require.NoError(t, err)
		assert.Equal(t, int64(7+at-skipped), got, "byte %d", at)
	}

	// The stream ends before that offset.
	got, err := input.StreamAt(input.Size()+1, first)
	require.NoError(t, err)
	assert.Equal(t, int64(7+len(places)-skipped), got)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	input.input.ctx = ctx //nolint:fatcontext // It takes the place of the one from the start.

	_, err = input.StreamAt(input.Size(), first)
	require.ErrorIs(t, err, ErrRead)

	native := newSource(bytes.NewReader(nil))

	got, err = native.StreamAt(100, timeline.Place{Offset: 60, Sample: 0, Stream: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(90), got, "a native file has no other bytes")
}

// TestConfine checks that a source stays in the first of two streams until it is released, and that only the bytes of
// one stream are joined.
func TestConfine(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(16, 0)
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info, pattern(300))
	next := flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(info, pattern(300))
	start := int64(len(slices.Concat(pages...)))

	input := openPages(t, slices.Concat(pages, next)...)
	assert.True(t, input.Paged())
	assert.Equal(t, int64(ogg.ReadSize), input.MoveCost())
	require.NoError(t, input.fill(NoLimit))

	offset := input.Place().Offset

	for _, confined := range []bool{true, false} {
		if confined {
			input.Confine(offset)
		} else {
			input.Release(0)
		}

		input.MoveTo(timeline.Place{Offset: offset, Sample: 0, Stream: 0})

		drain(input)

		assert.Equal(t, confined, input.End().Offset <= start)
	}

	assert.True(t, input.Joins(offset, start-1))
	assert.False(t, input.Joins(offset, input.End().Offset-1))

	// More pages can show that two places are in different streams.
	joined, err := input.ProveJoined(timeline.Place{Offset: offset, Sample: 0, Stream: 0}, start-1)
	require.NoError(t, err)
	assert.True(t, joined)

	joined, err = input.ProveJoined(timeline.Place{Offset: offset, Sample: 0, Stream: 0}, input.Size()-1)
	require.NoError(t, err)
	assert.False(t, joined)

	// These do nothing in a native file.
	native := newSource(bytes.NewReader(info))
	native.Confine(0)
	native.Release(0)
	assert.False(t, native.Paged())
	assert.Zero(t, native.MoveCost())
	assert.False(t, native.Joins(0, 1))
}

// TestCut checks that a source tells an Ogg file without its last page from a whole one, once it has come to the end.
func TestCut(t *testing.T) {
	t.Parallel()

	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(
		flactest.FixedInfo(80, 0), flactest.FixedRecording(1, 2, 3, 80).Frames...,
	)

	for missing, want := range []bool{false, true} {
		input := openPages(t, pages[:len(pages)-missing]...)
		assert.False(t, input.Cut(), "before the end")

		drain(input)

		assert.Equal(t, want, input.Cut(), "%d pages missing", missing)
	}

	assert.False(t, newSource(bytes.NewReader(nil)).Cut(), "a native file")
}
