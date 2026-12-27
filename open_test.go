// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenFailure checks that Open gives the error of a file, whichever read or seek fails first. A second
// stream in the file takes more of them.
func TestOpenFailure(t *testing.T) {
	t.Parallel()

	head, first, second := flactest.FixedInfo(500, 0), flactest.FixedRecording(35, 2, 100, 500), flactest.FixedRecording(36, 2, 30, 300)

	for name, data := range map[string][]byte{
		"native": slices.Concat(head, first.From(0), second.From(0)),
		"ogg": slices.Concat(append(
			flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(head, first.Frames...),
			flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(head, second.Frames...)...,
		)...),
	} {
		reads, seeks, err := flactest.Failures(data, func(file io.ReadSeeker) error {
			decoder, err := Open(t.Context(), file)
			assert.Equal(t, err == nil, decoder != nil, name)

			return err
		})
		require.NoError(t, err, name)
		assert.Greater(t, reads, 10, name)
		assert.Greater(t, seeks, 10, name)
	}
}

// TestOggOpenCost checks how often Open reads and moves a file. Another link after the first one costs little. Another
// stream of the same link that goes on for longer is read about twice. One that lies between the pages of the FLAC
// stream is mostly passed over, even when its first page is damaged. A frame that ends with its page costs no move.
func TestOggOpenCost(t *testing.T) {
	t.Parallel()

	const pages = 200

	head, made := flactest.FixedInfo(80, 0), flactest.FixedRecording(213, 2, 600, 80)
	audio := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
	full := flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025))
	long := bytes.Repeat(full, pages)

	mixed := [][]byte{flactest.Damaged(flactest.OggDecoy(flactest.OggFirst)), audio[0], flactest.OggDecoy(0)}
	for part := range slices.Chunk(audio[1:], 4) {
		mixed = append(append(mixed, part...), full)
	}

	for name, tt := range map[string]struct {
		file  [][]byte
		reads int
	}{
		"alone":               {audio, 40},
		"before a link":       {append(slices.Clone(audio), flactest.OggDecoy(flactest.OggFirst), long), 80},
		"with a damaged part": {mixed, 150},
		"with a longer part":  {slices.Concat([][]byte{flactest.OggDecoy(flactest.OggFirst)}, audio, [][]byte{long}), 3 * pages},
	} {
		file := flactest.NewBrittleFile(slices.Concat(tt.file...))

		decoder, err := Open(t.Context(), file)
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(600*80), length, name)
		assert.Less(t, math.MaxInt-file.Reads, tt.reads, name)
		assert.Less(t, math.MaxInt-file.Seeks, 40, name)
	}
}

// TestOggOpenLoneFrame checks a stream with a single frame that is not its first one. The frames of the stream after
// it do not change what the number of that frame counts, so a seek to the start gives what Read gave after Open.
func TestOggOpenLoneFrame(t *testing.T) {
	t.Parallel()

	head, made := flactest.VariableInfo(44100, 2, 16), flactest.FixedRecording(219, 2, 8, 20)
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames[1])
	next := flactest.OggStream{Segments: 2, Serial: flactest.LaterSerial}.Pages(head, made.Frames[2:]...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(append(pages, next...)...)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(21), length, "the number counts samples")

	want, end := flactest.ReadAll(decoder.Read, 100)
	require.NoError(t, decoder.Seek(t.Context(), 0))

	got, again := flactest.ReadAll(decoder.Read, 100)
	assert.Equal(t, want, got)
	assert.Equal(t, end, again)
	assert.Len(t, got, 2*(1+7*20))
}

// TestOggOpenFramesAfter checks a native stream that follows an Ogg file without a whole frame. Its first frame is the
// first one of the file, although the last link before it has no FLAC stream. Read gives it after Open.
func TestOggOpenFramesAfter(t *testing.T) {
	t.Parallel()

	head, made := flactest.FixedInfo(20, 0), flactest.FixedRecording(220, 2, 8, 20)
	lost := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, flactest.Damaged(made.Frames[0]))

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(
		slices.Concat(lost...), flactest.OggDecoy(flactest.OggFirst), head, made.From(0),
	)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(8*20), length)

	got, _ := flactest.ReadAll(decoder.Read, 100)
	assert.Equal(t, made.Samples, got)
}

// TestOggOpenJoined checks the length of a stream that starts inside a page with a whole frame, when another one
// follows it.
func TestOggOpenJoined(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(217, 2, 200, 80), flactest.FixedRecording(218, 2, 50, 80)
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), first.Frames...)
	next := flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(80, 0), later.Frames...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[3:], next)...)[100:]))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(200*80), length)
}
