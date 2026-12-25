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
