// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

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

// TestFindHeader checks the search for a header across reads of one byte, up to a header that the
// stream ends inside.
func TestFindHeader(t *testing.T) {
	t.Parallel()

	head := flactest.Noise(1, 1, 16, 16).Frame(5)
	size := len(head) - 2 - 1 - 32
	stream := slices.Concat([]byte{0xff, 0xf8, 0x00}, head[:size], []byte{0xff, 0xf8, 0x79})
	input := newSource(iotest.OneByteReader(bytes.NewReader(stream)))

	header, err := input.findHeader(t.Context(), timeline.Unknown)
	require.NoError(t, err)
	assert.Equal(t, int64(5), header.Number)
	assert.Equal(t, size, header.Size)
	assert.Equal(t, head[:size], input.buffer.Bytes())

	input.pass(1)

	_, err = input.findHeader(t.Context(), timeline.Unknown)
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

		_, err := input.findHeader(t.Context(), until)
		require.Equal(t, want, err)
		assert.LessOrEqual(t, input.offset, until+readSize)
	}
}

// TestFindHeaderErrors checks that a search ends with a read error or with the context.
func TestFindHeaderErrors(t *testing.T) {
	t.Parallel()

	_, err := newSource(iotest.ErrReader(flactest.ErrBroken)).findHeader(t.Context(), timeline.Unknown)
	require.ErrorIs(t, err, flactest.ErrBroken)

	ctx, cancel := context.WithCancel(t.Context())

	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) {
		cancel()

		return len(buffer), nil
	}))

	_, err = input.findHeader(ctx, timeline.Unknown)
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

		_, err := input.findHeader(t.Context(), until)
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

	_, err := input.findHeader(t.Context(), timeline.Unknown)
	require.NoError(t, err)

	for number := 1; number < 3; number++ {
		header, at, failure := input.headerAfter((number-1)*size+1, timeline.Unknown)
		require.NoError(t, failure)
		assert.Equal(t, int64(number), header.Number)
		assert.Equal(t, number*size, at)
		assert.Equal(t, int64(0), input.offset)
	}

	_, _, err = input.headerAfter(1, int64(size))
	require.Equal(t, io.EOF, err, "a header that starts too late")

	_, _, err = input.headerAfter(2*size+1, timeline.Unknown)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.From(0), input.buffer.Bytes())

	// The marker or the page of a stream before the next header ends the search.
	page := flactest.OggPacket(flactest.FLACSerial, 0, "packet")

	for _, start := range [][]byte{flactest.FixedInfo(16, 0), page} {
		input := newSource(bytes.NewReader(slices.Concat(made.Frames[0], start, made.From(1))))
		input.markers = 0

		_, err = input.More()
		require.NoError(t, err)

		_, at, failure := input.headerAfter(1, timeline.Unknown)
		require.ErrorIs(t, failure, errMarker)
		assert.Equal(t, len(made.Frames[0]), at)
	}
}

// TestHeaderAfterVideo checks that the search for a header stops before a long video when no header can start in front of
// it. A stray byte after the frame does not make it go on. A header that has begun ends after the video.
func TestHeaderAfterVideo(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(153, 1, 2, 16)
	video := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, "video"), 1000)
	size := len(made.Frames[0])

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
		pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(16, 0), test.packets...)
		start := len(pages[0])
		// The limit is inside the video.
		until := int64(start + len(pages[1]) + 100)
		file := bytes.NewReader(slices.Concat(pages[0], pages[1], video, slices.Concat(pages[2:]...)))

		input := newSource(file)
		input.input.file = file
		input.Unwrap(nil)
		input.moveTo(timeline.Place{Offset: int64(start)})
		require.NoError(t, input.fill(timeline.Unknown), name)

		held := bytes.Clone(input.buffer.Bytes())

		_, at, err := input.headerAfter(1, until)
		assert.Equal(t, held, input.buffer.Bytes()[:len(held)], name)

		if test.at > 0 {
			require.NoError(t, err, name)
			assert.Equal(t, test.at, at, name)

			continue
		}

		require.Equal(t, io.EOF, err, name)
		assert.Less(t, input.work.done, int64(len(video)), name)

		// The same header is within the reach of a longer search.
		_, at, err = input.headerAfter(1, file.Size())
		require.NoError(t, err, name)
		assert.Equal(t, len(test.packets[0]), at, name)
	}
}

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

// TestLook checks what a search comes to first, and how many bytes it passes over when one more read can complete
// it.
func TestLook(t *testing.T) {
	t.Parallel()

	head := flactest.Noise(1, 1, 16, 16).Header(0).Bytes()
	marker := []byte(flactest.Marker + "\x00\x00\x00\x22")
	page := []byte("OggS\x00")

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
		input := newSource(nil)
		input.markers = 0
		input.buffer.Write(tt.data)

		skipped, _, next := input.look(0)
		assert.Equal(t, tt.next, next, tt.name)
		assert.Equal(t, tt.skipped, skipped, tt.name)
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
		0:                {2, landmarkMarker},
		100:              {2, landmarkMarker},
		101:              {10, landmarkNone},
		timeline.Unknown: {10, landmarkNone},
	} {
		input := newSource(nil)
		input.offset, input.markers = 100, from
		input.buffer.WriteString("ab" + flactest.Marker + "\x00\x00\x00\x22")

		skipped, _, next := input.look(0)
		assert.Equal(t, tt.next, next, "from %d", from)
		assert.Equal(t, tt.skipped, skipped, "from %d", from)
	}
}

// TestHoldsFrame checks that a header counts wherever it starts, also when the bytes end inside it. Its first byte alone
// does not count, since a page of anything can end with it.
func TestHoldsFrame(t *testing.T) {
	t.Parallel()

	header := flactest.Noise(1, 2, 100, 16).Header(0).Bytes()

	assert.True(t, holdsFrame(append([]byte("other"), header...)))
	assert.True(t, holdsFrame(append([]byte("other"), header[:3]...)))
	assert.True(t, holdsFrame(append([]byte("other"), header[:2]...)))
	assert.False(t, holdsFrame(append([]byte("other"), header[:1]...)))
	assert.False(t, holdsFrame([]byte("other \xff bytes")))
	assert.False(t, holdsFrame(nil))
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
