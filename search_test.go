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

// TestOpenDamagedNeighbor damages the start of the first page of another stream, whose last byte is also the first one of
// every frame header. The streams of the file stay together, so a damaged page of one of them is not taken for audio.
func TestOpenDamagedNeighbor(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(33, 2, 6, 100)
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(100, 0), made.Frames...)
	neighbor, later := flactest.OggPacket(flactest.LaterSerial, flactest.OggFirst, "other\xff"), flactest.Damaged(flactest.OggDecoy(0))

	neighbor[0] ^= 1

	file := slices.Concat(flactest.OggDecoy(flactest.OggFirst), neighbor, pages[0], pages[1], later, slices.Concat(pages[2:]...))

	for _, decoder := range openBoth(t, file) {
		got := play(t, decoder)
		assert.Equal(t, made.Samples, got.samples)
		assert.Zero(t, got.stats.Silenced)
	}
}

// TestSearchDamagedPages damages each byte of the last metadata page of an Ogg stream, along with the start of the
// first page of audio. Every sample still plays, also after other bytes and when no other page has audio.
func TestSearchDamagedPages(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(26, 2, 6, 100)
	head := flactest.FixedInfo(100, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})

	for _, segments := range []int{1, 255} {
		pages := flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

		for at := range pages[1] {
			for _, before := range []string{"", "junk"} {
				file := append([]byte(before), slices.Concat(pages...)...)
				last := len(before) + len(pages[0])

				file[last+at] ^= 1
				file[last+len(pages[1])] ^= 1

				for _, decoder := range openBoth(t, file) {
					assert.True(t, slices.Equal(made.Samples, play(t, decoder).samples), "byte %d after %q", at, before)
				}
			}
		}
	}
}

// TestSearchContinuedPage checks an Ogg stream where the page with the audio is damaged, so that it seems to go on with
// the metadata. A metadata block with a wrong size then leads over all of it.
func TestSearchContinuedPage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(31, 2, 6, 100)
	head := flactest.FixedInfo(100, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	pages[1][bytes.IndexByte(pages[1], 0x80|flactest.TypePadding)+1] = 1
	pages[2][5] |= flactest.OggContinued

	for _, decoder := range openBoth(t, slices.Concat(pages...)) {
		assert.Equal(t, made.Samples, play(t, decoder).samples)
	}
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

	got := play(t, decoder)
	assert.Equal(t, slices.Concat(first.Samples, later.Samples), got.samples)
	assert.Equal(t, int64(len(first.Samples)/2), got.length)

	clear(pages[1])

	decoder, err = Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages, next)...)))
	require.NoError(t, err)
	assert.Equal(t, later.Samples, play(t, decoder).samples)
}
