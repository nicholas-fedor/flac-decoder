// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
)

// TestLenManyStreams checks a file of many short streams, in which a repeated look at a few frames finds them one by
// one. Zeros after each frame give the streams a size at which each look finds a later start than the first one.
func TestLenManyStreams(t *testing.T) {
	t.Parallel()

	const size = 80

	quiet := audio{channels: [][]int64{make([]int64, size)}, layout: 0, bitDepth: 16}
	file, room := fixedInfo(size, 0), 39200

	for _, frames := range []int{11, 22, 42, 79, 150, 284, 536, 1013, 1913, 2500, 2500, 2500, 2500, 2500, 2500} {
		for number := range uint64(frames) {
			made := quiet.header(number).Frame(make([]byte, 3))
			file = append(append(file, made...), make([]byte, max(0, room/frames-len(made)))...)
		}

		room = 11445
	}

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(11*size), length)
}

// TestLenFewStreams checks that Open reads only parts of a file in which three streams follow each other, with markers
// between them and without. All of them start with the same silence.
func TestLenFewStreams(t *testing.T) {
	t.Parallel()

	const frames, size, readSize = 2000, 80, 1000

	made := make([][]byte, 0, 3)
	for seed := range uint64(3) {
		made = append(made, quietStream(198+seed, 2, frames, size).from(0))
	}

	for name, start := range map[string][]byte{"marked": fixedInfo(size, 1), "unmarked": nil} {
		file := slices.Concat(fixedInfo(size, 0), made[0], start, made[1], start, made[2])

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
		assert.Less(t, readsOf(t, file, readSize), len(file)/readSize/4, name)
	}
}

// jumped returns an Ogg file in which another stream lacks its first frames and has the number of the stream before it.
// Both have 300 frames by STREAMINFO.
//
// Parameters:
//   - first: the number of pages of the first stream, or 0 for all of them.
//   - from: the number of the first frame of the other one.
//
// Returns:
//   - []byte: the file.
func jumped(first, from int) []byte {
	const size, frames = 300, 300

	layout, head := flactest.OggStream{Segments: 8, Serial: flacSerial}, fixedInfo(size, frames*size)

	pages := layout.Pages(head, fixedStream(321, 2, frames, size).frames...)
	if first > 0 {
		pages = pages[:first]
	}

	later := layout.Pages(head, fixedStream(322, 2, frames+200, size).frames[from:]...)

	return slices.Concat(slices.Concat(pages, later)...)
}

// TestLenJumpedPages checks that Open does not take the frames of another stream for more of the first one when only
// pages that its first look jumps over tell the two apart.
func TestLenJumpedPages(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		file []byte
		want int64
	}{
		// The first page of the other stream tells them apart.
		"a cut stream": {jumped(151, 256), 240},
		// So does the last page of the first one.
		"a whole stream": {jumped(0, 310), 300},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(test.file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want*300, length, name)
	}
}

// TestLenJumpedPagesErrors checks that Open gives every read error while it reads those pages.
func TestLenJumpedPagesErrors(t *testing.T) {
	t.Parallel()

	requireReadErrors(t, jumped(151, 256))
}

// TestLenDamagedLastPage checks that Open reads a file only once when its last page is cut off and the length in
// STREAMINFO is too low. That page then proves nothing, so the pages before it do not matter.
func TestLenDamagedLastPage(t *testing.T) {
	t.Parallel()

	const size, frames, readSize = 300, 4000, 1000

	pages := flactest.OggStream{Segments: 40, Serial: flacSerial}.Pages(
		fixedInfo(size, frames/2*size), fixedStream(323, 2, frames, size).frames...,
	)
	file := slices.Concat(pages...)
	file = file[:len(file)-1]

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(frames*size), length)
	assert.Less(t, readsOf(t, file, readSize), 2*len(file)/readSize)
}

// TestLenManyDamaged checks that Open does not take a repeat for the end of the stream when it has passed over that
// repeat, which it does after thousands of damaged frames.
func TestLenManyDamaged(t *testing.T) {
	t.Parallel()

	const size, frames = 4096, 200

	made := fixedStream(305, 2, frames, size).frames
	lost := make([][]byte, 0, 3000)

	for number := range uint64(cap(lost)) {
		lost = append(lost, damaged(tiny(number%frames, size)))
	}

	audio := slices.Concat(made, lost, made[150:151])
	info := fixedInfo(size, 0)

	for name, file := range map[string][]byte{
		"native": slices.Concat(info, slices.Concat(audio...)),
		"ogg":    slices.Concat(flactest.OggStream{Segments: 40, Serial: flacSerial}.Pages(info, audio...)...),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestLenFrameInside checks that Open does not search the bytes of the last frame of a stream. Its audio holds a whole
// frame with a higher number, and another stream follows.
func TestLenFrameInside(t *testing.T) {
	t.Parallel()

	const size, frames = 256, 200

	made, other := fixedStream(306, 2, frames, size).frames, fixedStream(307, 2, 8, size).from(0)
	hidden, holder := noise(308, 2, 16, 16).frame(frames+5), silence(size)

	// A sample takes two bytes.
	for at := range (len(hidden) + 1) / 2 {
		holder.channels[0][at] = int64(int16(binary.BigEndian.Uint16(append(hidden, 0)[2*at:])))
	}

	made[frames-1] = holder.frame(frames - 1)
	require.True(t, bytes.Contains(made[frames-1], hidden))

	info := fixedInfo(size, 0)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(info, slices.Concat(made...), info, other)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(frames*size), length)
}

// delayed returns an Ogg file without a length in STREAMINFO, in which a long run of a video lies between two pages of
// the audio.
//
// Parameters:
//   - size: the number of samples in a frame.
//   - before: the number of pages of the audio before the video, or how many come after it when it is negative.
//   - video: the number of pages of the video, which have 60,000 bytes each.
//   - streams: the frames of the streams, which follow each other and have the same number.
//
// Returns:
//   - []byte: the file.
func delayed(size, before, video int, streams ...[][]byte) []byte {
	var pages [][]byte

	for _, frames := range streams {
		layout := flactest.OggStream{Segments: 8, Serial: flacSerial}
		pages = slices.Concat(pages, layout.Pages(fixedInfo(uint16(size), 0), frames...))
	}

	if before < 0 {
		before += len(pages)
	}

	run := bytes.Repeat(flactest.OggPacket(otherSerial, 0, string(make([]byte, 60_000))), video)

	return slices.Concat(otherPage(flactest.OggFirst), slices.Concat(slices.Insert(pages, before, run)...))
}

// TestLenDelayed checks that the first look of Open does not jump over the end of the stream where a video takes up
// most of the bytes. The stream ends with a repeat, or a part of another one follows it.
func TestLenDelayed(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		// size is the number of samples in a frame, and frames the number of frames in the stream.
		size, frames int
		// from and to are the frames that follow. They are the stream's own when own is set, and those of another one
		// otherwise.
		from, to int
		own      bool
		// before and video tell where the video is and how long it is.
		before, video int
	}{
		"little audio before the video":   {80, 16, 0, 400, false, 2, 1},
		"little audio after the video":    {80, 106, 102, 105, true, -1, 5},
		"more samples than before":        {1000, 20, 0, 400, false, 2, 20},
		"more samples than after":         {1000, 200, 190, 199, true, -2, 5},
		"fewer for each byte than before": {1000, 60, 50, 59, true, -4, 2},
		"fewer for each byte than after":  {1000, 60, 0, 200, false, 2, 20},
		"numbers that go up":              {80, 115, 205, 210, false, -1, 1},
	} {
		made := fixedStream(301, 2, test.frames, test.size).frames
		streams := [][][]byte{slices.Concat(made, made[min(test.from, test.frames):min(test.to, test.frames)])}

		if !test.own {
			streams = [][][]byte{made, fixedStream(302, 2, test.to, test.size).frames[test.from:]}
		}

		decoder, err := Open(t.Context(), bytes.NewReader(delayed(test.size, test.before, test.video, streams...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(test.frames*test.size), length, name)
	}
}

// TestLenDelayedErrors checks that Open gives every read error while it goes back over such a jump.
func TestLenDelayedErrors(t *testing.T) {
	t.Parallel()

	made := fixedStream(301, 2, 106, 1000).frames

	requireReadErrors(t, delayed(1000, -2, 20, slices.Concat(made, made[102:105])))
}

// TestLenDelayedReads checks that Open does not search every jump of its first look in a healthy Ogg file.
func TestLenDelayedReads(t *testing.T) {
	t.Parallel()

	const size, frames = 1000, 1200

	loud, other := fixedStream(303, 2, frames, size).frames, fixedStream(304, 2, frames/2, size).frames
	grown := slices.Clone(loud)

	for number := range uint64(frames / 2) {
		grown[number] = tiny(number, size)
	}

	shorter := func(_, page int) int {
		if page > 200 {
			return 0
		}

		return 30_000
	}

	for name, test := range map[string]struct {
		file []byte
		most int
	}{
		"growing frames":   {film(func(int, int) int { return 0 }, 0, grown), 200},
		"a shorter stream": {film(func(int, int) int { return 10_000 }, 0, loud, other), 500},
		"a shorter video":  {film(shorter, 0, loud), 350},
		"a long video":     {delayed(size, -3, 100, loud), 700},
	} {
		assert.Less(t, readsOf(t, test.file, readSize), test.most, name)
	}
}

// TestFurther checks how far the first look jumps from a frame in the middle of the file. It checks every frame where
// at most 32 KiB of the audio lie on one side of it, which only an Ogg file can hide. It halves the bytes when the
// search ends before the last frame.
func TestFurther(t *testing.T) {
	t.Parallel()

	const (
		// The largest frame has 1 KiB, so 32 of them take 32 KiB.
		largest, all    = 1 << 10, 1000
		low, last       = 5_000_000, 10_000_000
		next, jump, end = low + 300, low + low/4, last + 1
	)

	for name, test := range map[string]struct {
		pages *ogg.Reader
		// frame is the number of the frame, and total the length in STREAMINFO in frames.
		frame, total int64
		// high is where the search ends.
		high, want int64
	}{
		"near the start":              {new(ogg.Reader), 32, 0, end, next},
		"after the start":             {new(ogg.Reader), 33, 0, end, jump},
		"before the end":              {new(ogg.Reader), all - 33, 0, end, jump},
		"near the end":                {new(ogg.Reader), all - 32, 0, end, next},
		"near an end that is certain": {new(ogg.Reader), all - 32, all, end, jump},
		"past the last number":        {new(ogg.Reader), all + 1, 0, end, jump},
		"a native file":               {nil, 32, 0, end, jump},
		"a search that ends before":   {nil, 32, 0, next + walkSize + 2, next + walkSize/2 + 1},
		"near the end of the search":  {nil, 32, 0, next + walkSize, next},
		"an Ogg search that ends":     {new(ogg.Reader), 100, 0, next + pageWalk + 2, next + pageWalk/2 + 1},
		"near the end of that search": {new(ogg.Reader), 100, 0, next + pageWalk, next},
	} {
		var decoder Decoder

		decoder.source.pages, decoder.position.total = test.pages, test.total*partBlock
		decoder.largest, decoder.position.limit.sample = largest, all*partBlock

		at := mark{offset: low, sample: test.frame * partBlock, header: numbered(test.frame, partBlock, false)}

		assert.Equal(t, test.want, decoder.further(at, next, span{last: last, high: test.high}), name)
	}
}
