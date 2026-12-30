// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestExhausted checks whether a search that finds no header in an Ogg file has gone over all bytes before its
// limit.
func TestExhausted(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(16, 0)
	head := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info)[0]
	silent, marked := flactest.OggPacket(flactest.FLACSerial, 0, "\x00\x00"), flactest.OggPacket(flactest.FLACSerial, 0, string(info))

	// want is false when a marker or the end of the file stops the search before its limit.
	for name, test := range map[string]struct {
		// pages are the pages after the first one, and until is the limit from there on.
		pages []byte
		until int
		err   error
		want  bool
	}{
		"a video":              {flactest.OggPacket(flactest.OtherSerial, 0, "video"), 1, io.EOF, true},
		"the end":              {silent, len(silent) + 1, io.EOF, false},
		"the end at once":      {nil, 1, io.EOF, false},
		"a marker":             {marked, len(marked) - 1, ErrMarker, false},
		"the middle of a page": {slices.Concat(silent, silent), len(silent) - 1, io.EOF, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(bytes.NewReader(slices.Concat(head, test.pages)))
			input.markers = int64(len(head))

			until := input.markers + int64(test.until)

			_, err := input.FindHeader(t.Context(), until)
			require.Equal(t, test.err, err)
			assert.Equal(t, test.want, input.Exhausted(until))
		})
	}
}

// TestFindHeader checks the search for a header across reads of one byte, up to a header that the
// stream ends inside.
func TestFindHeader(t *testing.T) {
	t.Parallel()

	head := flactest.Noise(1, 1, 16, 16).Frame(5)
	size := len(head) - 2 - 1 - 32
	stream := slices.Concat([]byte{0xff, 0xf8, 0x00}, head[:size], []byte{0xff, 0xf8, 0x79})
	input := newSource(iotest.OneByteReader(bytes.NewReader(stream)))

	header, err := input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)
	assert.Equal(t, int64(5), header.Number)
	assert.Equal(t, size, header.Size)
	assert.Equal(t, head[:size], input.buffer.Bytes())

	input.Pass(1)

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.ErrUnexpectedEOF, err)
	assert.Equal(t, []byte{0xff, 0xf8, 0x79}, input.buffer.Bytes())
}

// TestFindHeaderUntil checks that a search ends before a header that starts too late, and that it does
// not read further.
func TestFindHeaderUntil(t *testing.T) {
	t.Parallel()

	stream := append(make([]byte, 2*readSize), flactest.Noise(1, 1, 16, 16).Frame(5)...)

	for until, want := range map[int64]error{1: io.EOF, 2 * readSize: io.EOF, 2*readSize + 1: nil} {
		input := newSource(bytes.NewReader(stream))

		_, err := input.FindHeader(t.Context(), until)
		require.Equal(t, want, err)
		assert.LessOrEqual(t, input.offset, until+readSize)
	}
}

// TestFindHeaderErrors checks that a search ends with a read error or with the context.
func TestFindHeaderErrors(t *testing.T) {
	t.Parallel()

	_, err := newSource(iotest.ErrReader(flactest.ErrBroken)).FindHeader(t.Context(), NoLimit)
	require.ErrorIs(t, err, flactest.ErrBroken)

	ctx, cancel := context.WithCancel(t.Context())

	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) {
		cancel()

		return len(buffer), nil
	}))

	_, err = input.FindHeader(ctx, NoLimit)
	require.ErrorIs(t, err, context.Canceled)
}

// TestFindHeaderUntilPage checks that a search does not read a page from an offset on, unless a header goes on there.
func TestFindHeaderUntilPage(t *testing.T) {
	t.Parallel()

	head := string(flactest.Noise(1, 1, 16, 16).Header(0).Bytes())
	start := flactest.OggPacket(flactest.FLACSerial, 0, "\xff\xf8")
	until := int64(len(start))

	for cut, want := range []error{io.EOF, nil, nil} {
		// The page ends after the first bytes of the header.
		before := flactest.OggPacket(flactest.FLACSerial, 0, "\x00\x00"[cut:]+head[:cut])
		input := newSource(bytes.NewReader(slices.Concat(before, flactest.OggPacket(flactest.FLACSerial, flactest.OggContinued, head[cut:]))))

		input.pages = ogg.NewReader(&input.input, start, -until, nil)

		_, err := input.FindHeader(t.Context(), until)
		assert.Equal(t, want, err, "%d bytes", cut)
	}
}

// TestHeaderAfter checks the search for the header after one in the unused bytes across reads of one byte, and that it
// leaves all of them unused.
func TestHeaderAfter(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(153, 1, 3, 16)
	size := len(made.Frames[0])
	input := newSource(iotest.OneByteReader(bytes.NewReader(made.From(0))))

	_, err := input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)

	for number := 1; number < 3; number++ {
		header, at, failure := input.HeaderAfter((number-1)*size+1, NoLimit)
		require.NoError(t, failure)
		assert.Equal(t, int64(number), header.Number)
		assert.Equal(t, number*size, at)
		assert.Equal(t, int64(0), input.offset)
	}

	_, _, err = input.HeaderAfter(1, int64(size))
	require.Equal(t, io.EOF, err, "a header that starts too late")

	_, _, err = input.HeaderAfter(2*size+1, NoLimit)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.From(0), input.buffer.Bytes())

	// The marker or the page of a stream before the next header ends the search.
	page := flactest.OggPacket(flactest.FLACSerial, 0, "packet")

	for _, start := range [][]byte{flactest.FixedInfo(16, 0), page} {
		input := New(t.Context(), bytes.NewReader(slices.Concat(made.Frames[0], start, made.From(1))))

		_, err = input.More()
		require.NoError(t, err)

		_, at, failure := input.HeaderAfter(1, NoLimit)
		require.ErrorIs(t, failure, ErrMarker)
		assert.Equal(t, len(made.Frames[0]), at)
	}
}

// TestHeaderAfterVideo checks that the search for a header stops before a long video when no header can start in front of
// it. A stray byte after the frame does not make it go on. A header that has begun ends after the video.
func TestHeaderAfterVideo(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(153, 1, 2, 16)
	film := bytes.Repeat(video, 1000)
	size := len(made.Frames[0])

	// The cases differ in what the first packet of the FLAC stream holds after its frame.
	for name, test := range map[string]struct {
		packets [][]byte
		// at is the number of bytes before the header, or 0 when the search does not find it.
		at int
	}{
		"nothing": {packets: made.Frames, at: 0},
		"stray":   {packets: [][]byte{append(slices.Clone(made.Frames[0]), 'o'), made.Frames[1]}, at: 0},
		// A page holds 255 bytes, and the last one of the first page starts the header.
		"begun": {packets: [][]byte{slices.Concat(made.Frames[0], make([]byte, 254-size), made.Frames[1])}, at: 254},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(16, 0), test.packets...)
			start := len(pages[0])
			// The limit is inside the video.
			until := int64(start + len(pages[1]) + 100)

			input := openPages(t, slices.Insert(pages, 2, film)...)
			input.MoveTo(timeline.Place{Offset: int64(start)})
			require.NoError(t, input.fill(NoLimit))

			held := bytes.Clone(input.buffer.Bytes())

			_, at, err := input.HeaderAfter(1, until)
			assert.Equal(t, held, input.buffer.Bytes()[:len(held)])

			if test.at > 0 {
				require.NoError(t, err)
				assert.Equal(t, test.at, at)

				return
			}

			require.Equal(t, io.EOF, err)
			assert.Less(t, input.Work.Done, int64(len(film)))

			// The same header is within the reach of a longer search.
			_, at, err = input.HeaderAfter(1, input.Size())
			require.NoError(t, err)
			assert.Equal(t, len(test.packets[0]), at)
		})
	}
}

// TestLook checks what a search comes to first, and how many bytes it passes over when one more read can complete
// it.
func TestLook(t *testing.T) {
	t.Parallel()

	head := flactest.Noise(1, 1, 16, 16).Header(0).Bytes()
	marker := []byte(flactest.Marker + "\x00\x00\x00\x22")
	page := []byte("OggS\x00")

	// next is what the search comes to first, and skipped is the number of bytes that it passes over.
	tests := []struct {
		name    string
		data    []byte
		skipped int
		next    landmark
	}{
		{"nothing", []byte("other"), 2, landmarkNone},
		{"header", slices.Concat([]byte("ab"), head), 2, landmarkHeader},
		{"cut header", slices.Concat([]byte("other"), head[:4]), 2, landmarkCut},
		{"marker", slices.Concat([]byte("ab"), marker, page, head), 2, landmarkMarker},
		{"page", slices.Concat([]byte("ab"), page, marker, head), 2, landmarkPage},
		{"header before both", slices.Concat(head, page, marker), 0, landmarkHeader},
		{"start of a marker", []byte("other fLa"), 6, landmarkNone},
		{"marker without STREAMINFO", []byte("other bytes fLaC\x00"), 12, landmarkNone},
		{"start of a page", []byte("other bytes OggS"), 12, landmarkNone},
		{"start of a page and a marker", []byte("other bytes OggSfLaC"), 16, landmarkNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := New(t.Context(), nil)
			input.buffer.Write(tt.data)

			skipped, _, next := input.look(0)
			assert.Equal(t, tt.next, next)
			assert.Equal(t, tt.skipped, skipped)
		})
	}

	input := newSource(nil)
	input.buffer.Write(slices.Concat(page, marker, head))
	input.Unwrap(nil)
	input.buffer.Write(slices.Concat(marker, page, head))

	skipped, _, next := input.look(0)
	assert.Equal(t, landmarkHeader, next, "neither counts inside an Ogg stream whose start is known")
	assert.Equal(t, len(page)+len(marker), skipped)
}

// TestLookFrom checks that a search stops at a marker only when it starts at an offset or after it.
func TestLookFrom(t *testing.T) {
	t.Parallel()

	for from, tt := range map[int64]struct {
		skipped int
		next    landmark
	}{
		0:       {2, landmarkMarker},
		100:     {2, landmarkMarker},
		101:     {10, landmarkNone},
		NoLimit: {10, landmarkNone},
	} {
		input := newSource(nil)
		input.offset, input.markers = 100, from
		input.buffer.WriteString("ab" + flactest.Marker + "\x00\x00\x00\x22")

		skipped, _, next := input.look(0)
		assert.Equal(t, tt.next, next, "from %d", from)
		assert.Equal(t, tt.skipped, skipped, "from %d", from)
	}
}

// TestFindFrame checks that a header counts wherever it starts, also when it is cut for good. Its first byte alone gives
// the offset but does not count, since a page of anything can end with it.
func TestFindFrame(t *testing.T) {
	t.Parallel()

	const before = "other"

	header := flactest.Noise(1, 2, 100, 16).Header(0).Bytes()

	for size := range len(header) + 1 {
		for _, ended := range []bool{false, true} {
			at, found := findFrame(append([]byte(before), header[:size]...), ended)
			assert.Len(t, before, at, "%d bytes of the header", size)
			assert.Equal(t, size == len(header) || ended && size > 1, found, "%d bytes of the header", size)
		}
	}

	at, found := findFrame([]byte("other \xff bytes"), true)
	assert.Len(t, "other \xff bytes", at)
	assert.False(t, found)
}
