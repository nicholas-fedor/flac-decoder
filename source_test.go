// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// pattern returns bytes that show where they are from.
func pattern(size int) []byte {
	data := make([]byte, size)
	for at := range data {
		data[at] = byte(at * 7 / 5)
	}

	return data
}

// newSource returns a source that has read nothing.
func newSource(reader io.Reader) *source {
	return &source{
		input: input{reader: reader, ctx: context.Background(), file: nil, offset: 0, size: 0}, err: nil, buffer: bytes.Buffer{}, offset: 0, moved: false, markers: timeline.Unknown,
	}
}

// TestSourceMore checks that the unused bytes keep their start while the buffer grows and moves.
func TestSourceMore(t *testing.T) {
	t.Parallel()

	data := pattern(10 * readSize)
	input := newSource(bytes.NewReader(data))
	used := 0

	for {
		window, err := input.More()
		if err != nil {
			require.Equal(t, io.EOF, err)

			break
		}

		require.True(t, bytes.HasPrefix(data[used:], window), "after %d bytes", used)

		// Half of the window is used each time, so the rest has to move.
		used += len(input.pass(len(window) / 2))
	}

	assert.Equal(t, data[used:], input.buffer.Bytes())
	assert.Equal(t, int64(used), input.offset)
}

// TestSourceErrors checks that an error is given once and after the bytes that came with it, that the
// next read tries again, and that the end stays the end.
func TestSourceErrors(t *testing.T) {
	t.Parallel()

	input := newSource(&flactest.Steps{
		{Err: flactest.ErrBroken, Data: []byte("ab")},
		{Err: nil, Data: nil},
		{Err: nil, Data: []byte("c")},
		{Err: flactest.ErrBroken, Data: nil},
		{Err: io.EOF, Data: []byte("d")},
	})

	require.NoError(t, input.fill(timeline.Unknown))
	assert.Equal(t, "ab", input.buffer.String())

	err := input.fill(timeline.Unknown)
	require.ErrorIs(t, err, flactest.ErrBroken)
	require.ErrorIs(t, err, errRead)

	require.NoError(t, input.fill(timeline.Unknown))
	assert.Equal(t, "abc", input.buffer.String())
	require.ErrorIs(t, input.fill(timeline.Unknown), flactest.ErrBroken)

	require.NoError(t, input.fill(timeline.Unknown))
	require.Equal(t, io.EOF, input.fill(timeline.Unknown))
	require.Equal(t, io.EOF, input.fill(timeline.Unknown))
	assert.Equal(t, "abcd", input.buffer.String())
}

// TestSourceNoProgress checks that a reader that gives nothing is given up on.
func TestSourceNoProgress(t *testing.T) {
	t.Parallel()

	input := newSource(flactest.ReaderFunc(func([]byte) (int, error) { return 0, nil }))

	require.ErrorIs(t, input.fill(timeline.Unknown), io.ErrNoProgress)
}

// TestSourceLimit checks that a window stops growing at the size of the largest frame.
func TestSourceLimit(t *testing.T) {
	t.Parallel()

	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) { return len(buffer), nil }))

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.GreaterOrEqual(t, input.buffer.Len(), maxFrameSize)
	assert.Less(t, input.buffer.Len(), 2*maxFrameSize)
}

// TestSourceRelease checks that a buffer grown by a frame that looks endless is given up once its bytes are
// used, and that those left over stay.
func TestSourceRelease(t *testing.T) {
	t.Parallel()

	data := pattern(256)
	input := newSource(flactest.ReaderFunc(func(buffer []byte) (int, error) { return copy(buffer, data), nil }))

	input.buffer.Grow(maxKept + 1)

	require.NoError(t, input.fill(timeline.Unknown))
	assert.Equal(t, data, input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)

	input.buffer.Grow(maxKept + 1)
	input.pass(100)

	require.NoError(t, input.fill(timeline.Unknown))
	assert.Equal(t, slices.Concat(data[100:], data), input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)
}

// TestSourceFile checks that a source reads a file from wherever it is moved to.
func TestSourceFile(t *testing.T) {
	t.Parallel()

	data := pattern(3 * readSize)
	file := bytes.NewReader(data)
	input := newSource(file)
	input.input.file, input.moved = file, true

	// expect reads bytes and compares them with those of the file.
	expect := func(offset, size int) {
		t.Helper()

		got := make([]byte, size)

		_, err := io.ReadFull(input, got)
		require.NoError(t, err)
		assert.Equal(t, data[offset:offset+size], got)
		assert.Equal(t, int64(offset+size), input.offset+int64(input.ahead))
	}

	expect(0, 10)

	// Within the bytes at hand, and past them.
	for _, ahead := range []int{100, 2 * readSize} {
		at := int(input.offset) + input.ahead + ahead

		offset, err := input.Seek(int64(ahead), io.SeekCurrent)
		require.NoError(t, err)
		assert.Equal(t, int64(at), offset)
		expect(at, 20)
	}

	input.held = landmarkHeader
	input.moveTo(timeline.Place{Offset: 5})
	assert.Equal(t, landmarkNone, input.held)
	expect(5, 10)
	expect(15, 50)

	input.moveTo(timeline.Place{Offset: int64(len(data)) + 7})

	_, err := input.Read(make([]byte, 1))
	require.Equal(t, io.EOF, err)

	// The end of the file is not the end of the source.
	input.moveTo(timeline.Place{Offset: int64(len(data)) - 1})
	expect(len(data)-1, 1)

	_, err = input.Seek(0, io.SeekStart)
	require.ErrorIs(t, err, errors.ErrUnsupported)

	_, err = newSource(file).Seek(1, io.SeekCurrent)
	require.ErrorIs(t, err, errors.ErrUnsupported)
}

// TestSourceOgg checks the places of the bytes that a source gives from an Ogg file, when it holds one page and when
// it holds all of them. A source does not move by a number of bytes there.
func TestSourceOgg(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(16, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: pattern(700)})
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(head)
	places := flactest.OggPlaces(pages)
	file := slices.Concat(pages...)

	for _, ahead := range []bool{false, true} {
		// The end of the file comes with its last bytes.
		input := newSource(iotest.DataErrReader(bytes.NewReader(file)))
		input.input.file = bytes.NewReader(file)

		start := make([]byte, 4)

		_, err := io.ReadFull(input, start)
		require.NoError(t, err)
		input.Unwrap(start)
		require.NoError(t, input.err)

		_, err = input.Seek(1, io.SeekCurrent)
		require.ErrorIs(t, err, errors.ErrUnsupported)

		for err = nil; ahead && err == nil; {
			_, err = input.More()
		}

		for at := range head {
			if input.buffer.Len() == 0 {
				require.NoError(t, input.fill(timeline.Unknown))
			}

			assert.Equal(t, int64(places[at]), input.offset, "byte %d", at)
			assert.Equal(t, head[at:at+1], input.pass(1))
			assert.Equal(t, int64(places[at]+1), input.end, "byte %d", at)
		}

		require.Equal(t, io.EOF, input.fill(timeline.Unknown))
	}
}

// TestSourceExhausted checks whether a search that finds no header in an Ogg file has gone over all bytes before its
// limit.
func TestSourceExhausted(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(16, 0)
	head := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info)[0]
	silent, marked := flactest.OggPacket(flactest.FLACSerial, 0, "\x00\x00"), flactest.OggPacket(flactest.FLACSerial, 0, string(info))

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
		"a marker":             {marked, len(marked) - 1, errMarker, false},
		"the middle of a page": {slices.Concat(silent, silent), len(silent) - 1, io.EOF, true},
	} {
		input := newSource(bytes.NewReader(slices.Concat(head, test.pages)))
		input.markers = int64(len(head))

		until := input.markers + int64(test.until)

		_, err := input.findHeader(t.Context(), until)
		require.Equal(t, test.err, err, name)
		assert.Equal(t, test.want, input.exhausted(until), name)
	}
}

// TestSourceWork checks how much of an Ogg file counts as work. Each byte of the file counts once, whether it is in the
// FLAC stream or not. After a move, only the bytes from there on count again, although the source reads earlier ones.
// The video at the end counts only once, since the source does not go over it again.
func TestSourceWork(t *testing.T) {
	t.Parallel()

	video := flactest.OggPacket(flactest.OtherSerial, 0, "video")
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(16, 0), pattern(300), pattern(200))
	pages = slices.Insert(pages, 2, video, video)
	audio := slices.Concat(pages[:len(pages)-1]...)
	data := slices.Concat(audio, video)

	file := bytes.NewReader(data)
	input := newSource(file)
	input.input.file = file
	input.Unwrap(nil)
	require.NoError(t, input.fill(timeline.Unknown))
	input.pages.Confine(input.offset)

	for _, tt := range []struct{ start, want int }{
		{len(audio) - 1, 1 + len(video)}, {0, len(audio)}, {len(pages[0]) + 1, len(audio) - len(pages[0]) - 1}, {len(data) - 1, 0},
	} {
		before := input.work.done

		input.moveTo(timeline.Place{Offset: int64(tt.start)})

		for input.fill(timeline.Unknown) == nil {
			input.pass(input.buffer.Len())
		}

		assert.Equal(t, int64(tt.want), input.work.done-before, "from byte %d", tt.start)
	}
}

// TestSourceRuns checks that a frame cannot go on over an endless number of pages. The size of the reads of a native
// stream does not count.
func TestSourceRuns(t *testing.T) {
	t.Parallel()

	native := newSource(iotest.OneByteReader(bytes.NewReader(make([]byte, maxRuns+100))))

	for range maxRuns + 100 {
		_, err := native.More()
		require.NoError(t, err)
	}

	pages := bytes.Repeat(flactest.OggPacket(flactest.FLACSerial, 0, "f"), maxRuns+100)
	input := newSource(io.MultiReader(bytes.NewReader(flactest.OggPacket(flactest.FLACSerial, 0, "\xff\xf8")), bytes.NewReader(pages)))
	input.Unwrap(nil)

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.Equal(t, maxRuns+1, input.buffer.Len())
}
