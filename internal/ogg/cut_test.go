// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestReaderCutOff checks which ends of a file show that the FLAC stream lacks its last page.
func TestReaderCutOff(t *testing.T) {
	t.Parallel()

	start := slices.Concat(flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, audio))
	last := flactest.OggPacket(flacSerial, flagLast, audio)
	later := flactest.OggPacket(otherSerial, flagFirst, "other")

	second, sounding := flactest.OggPacket(secondSerial, flagFirst, first), flactest.OggPacket(secondSerial, 0, audio)

	unflagged := bytes.Clone(last)
	unflagged[flagsAt] = 0

	// changed returns the last page with another value in one of its bytes, which its checksum shows.
	changed := func(at int) []byte {
		page := bytes.Clone(last)
		page[at] ^= 0x10

		return page
	}

	// Each case has what follows the first page with audio.
	for name, tt := range map[string]struct {
		after []byte
		want  bool
	}{
		"nothing":                             {nil, true},
		"the last page":                       {last, false},
		"a damaged last page":                 {flactest.Damaged(last), false},
		"a last page with a larger size":      {changed(headerSize), true},
		"a last page with a damaged start":    {changed(0), false},
		"a last page with a damaged number":   {changed(serialAt), false},
		"a damaged page without the flag":     {flactest.Damaged(flactest.OggPacket(flacSerial, 0, audio)), false},
		"a last page with a damaged flag":     {unflagged, false},
		"part of the last page":               {last[:len(last)-1], true},
		"the first byte of a page":            {last[:1], true},
		"other bytes that start like a page":  {[]byte("OggSother"), false},
		"more bytes that start like a page":   {append([]byte("OggSother"), make([]byte, headerSize)...), false},
		"part of the header of a page":        {last[:headerSize-1], true},
		"the last page and part of a page":    {append(bytes.Clone(last), last[:10]...), false},
		"part of a page of another stream":    {later[:len(later)-1], true},
		"part of the header of another page":  {later[:headerSize-1], true},
		"a page of another stream":            {flactest.OggPacket(otherSerial, flagLast, "other"), true},
		"the last page and another stream":    {append(bytes.Clone(last), later...), false},
		"a second stream without a last page": {slices.Concat(last, second, sounding), true},
		"a second stream without audio":       {slices.Concat(last, second), false},
		"a page inside a long frame":          {flactest.OggPacket(flacSerial, flagContinued, "more"), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := append(bytes.Clone(start), tt.after...)
			file := bytes.NewReader(data)
			reader := startReader(file)

			collect(t, data, reader.all)
			assert.Equal(t, tt.want, reader.Cut())

			// A move back and to the end does not change it.
			for _, offset := range []int64{0, int64(len(data)), int64(len(start)) - 1} {
				move(t, reader, file, offset)
				assert.False(t, reader.Cut(), "before the end")

				collect(t, data, reader.all)
				assert.Equal(t, tt.want, reader.Cut(), "from offset %d", offset)
			}

			// A confined reader remembers that it finds nothing more at the end. It then gives the same answer without
			// reading the pages again.
			reader.Confine(int64(len(start)) - 1)
			move(t, reader, file, int64(len(data)))
			collect(t, data, reader.all)

			want := reader.Cut()

			move(t, reader, file, int64(len(data)))
			assert.False(t, reader.Cut(), "before the end again")

			collect(t, data, reader.all)
			assert.Equal(t, want, reader.Cut(), "from the end again")
		})
	}
}

// TestReaderCutHeader checks a file that ends inside a page header with bytes that a frame can start with. It ends the
// same way after each of them.
func TestReaderCutHeader(t *testing.T) {
	t.Parallel()

	start := slices.Concat(flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, audio))

	next := flactest.OggPacket(flacSerial, 0, audio)
	copy(next[flagsAt+1:], bytes.Repeat([]byte{syncFirst}, serialAt-flagsAt-1))

	for size := 1; size < headerSize; size++ {
		data := append(bytes.Clone(start), next[:size]...)
		reader := NewReader(bytes.NewReader(data), nil, 0, findHeader)

		collect(t, data, reader.all)
		assert.True(t, reader.Cut(), "%d bytes", size)
	}
}

// TestReaderCutVideo checks a file with a video beside the FLAC stream. A damaged page with the number of the video can
// be the last page of the FLAC stream. An intact page of the video cannot.
func TestReaderCutVideo(t *testing.T) {
	t.Parallel()

	start := filmStart()
	video := flactest.OggPacket(otherSerial, flagLast, "other")

	// after is what the file ends with, and want reports whether the stream is cut off.
	for name, tt := range map[string]struct {
		after []byte
		want  bool
	}{
		"an intact page": {video, true},
		"a damaged page": {flactest.Damaged(video), false},
		"a cut page":     {video[:len(video)-1], true},
		"a damaged page before a frame": {
			append(flactest.Damaged(video), flactest.OggPacket(flacSerial, 0, audio)...), true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := append(bytes.Clone(start), tt.after...)
			reader := startReader(bytes.NewReader(data))

			collect(t, data, reader.all)
			assert.Equal(t, tt.want, reader.Cut())
		})
	}
}

// TestReaderCutJump checks that a damaged page of a later stream does not hide the cut, not even after a jump to it.
func TestReaderCutJump(t *testing.T) {
	t.Parallel()

	// The start of the later stream is as far before the damaged page as a move goes back.
	start := slices.Concat(flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, audio))
	later := flactest.OggPacket(otherSerial, flagFirst, "other")
	other := flactest.OggPacket(otherSerial, 0, string(make([]byte, maxPageSize/2)))
	damaged := len(start) + len(later) + 2*len(other)
	data := slices.Concat(start, later, other, other, flactest.Damaged(other), other)

	file := bytes.NewReader(data)
	reader := startReader(file)

	collect(t, data, reader.Metadata)

	for _, offset := range []int64{int64(damaged), 0, int64(len(data))} {
		move(t, reader, file, offset)
		collect(t, data, reader.all)
	}

	assert.True(t, reader.Cut())
}

// TestReaderCutLaterVideo checks a damaged page of a later video after a jump past the first page of that video. The
// reader then takes the page to be beside the FLAC stream, until it has come from the start.
func TestReaderCutLaterVideo(t *testing.T) {
	t.Parallel()

	start := filmStart()
	again := flactest.OggPacket(otherSerial, flagFirst, "other")
	second := flactest.OggPacket(secondSerial, flagFirst, "other")
	video := flactest.OggPacket(otherSerial, 0, "other")
	damaged, unknown := flactest.Damaged(video), flactest.Damaged(flactest.OggPacket(secondSerial, 0, "other"))

	// Each case has what follows the first page with audio, up to the jump and after it.
	for name, tt := range map[string]struct {
		before []byte
		after  []byte
		want   bool
	}{
		"the number of the first video": {again, slices.Concat(video, damaged), true},
		"a number of the later group":   {slices.Concat(again, second), slices.Concat(video, unknown), true},
		"a number of neither group":     {again, slices.Concat(video, unknown), true},
		"an intact page after the damaged one": {
			again, slices.Concat(video, unknown, flactest.OggPacket(secondSerial, 0, "other")), true,
		},
		"a jump between the first pages": {again, slices.Concat(second, video, damaged), true},
		"a damaged page before the later video": {
			slices.Concat(damaged, again), slices.Concat(video, damaged), false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(start, tt.before, tt.after)

			for _, jumps := range [][]int64{{0}, {int64(len(data) - len(tt.after)), 0}} {
				file := bytes.NewReader(data)
				reader := startReader(file)

				collect(t, data, reader.Metadata)

				for _, offset := range jumps {
					move(t, reader, file, offset)
					collect(t, data, reader.all)
				}

				assert.Equal(t, tt.want, reader.Cut(), "after moves to %d", jumps)
			}
		})
	}
}

// TestReaderCutTwice checks a file with two damaged pages that can be the last one of the FLAC stream, by their place.
// Only the one after its last known page counts, also when the reader has gone back and met the other one again.
func TestReaderCutTwice(t *testing.T) {
	t.Parallel()

	damaged := flactest.Damaged(flactest.OggPacket(otherSerial, 0, "other"))
	start := slices.Concat(filmStart(), damaged, flactest.OggPacket(flacSerial, 0, audio))
	data := append(bytes.Clone(start), damaged...)

	file := bytes.NewReader(data)
	reader := startReader(file)

	collect(t, data, reader.all)
	assert.False(t, reader.Cut())

	// The reader stops before the last page.
	move(t, reader, file, 0)
	collect(t, data, func() (Part, error) { return reader.Next(int64(len(start))) })

	move(t, reader, file, int64(len(data)))
	collect(t, data, reader.all)
	assert.False(t, reader.Cut(), "after a move back")
}

// TestReaderCut cuts a file after each of its first bytes. Every byte of the FLAC stream that is left is given.
func TestReaderCut(t *testing.T) {
	t.Parallel()

	made := linkFile()

	for size := range int(made.starts[len(made.starts)-2]) {
		data := made.data[:size]

		got := collect(t, data, startReader(bytes.NewReader(data)).all)
		want, _ := slices.BinarySearch(made.given, int64(size))

		require.GreaterOrEqual(t, len(got), want, "cut to %d bytes", size)
		assert.True(t, slices.Equal(made.given[:want], got[:want]), "cut to %d bytes", size)
	}
}
