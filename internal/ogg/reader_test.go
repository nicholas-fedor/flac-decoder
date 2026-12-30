// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestReaderNext reads files with several streams from their start.
func TestReaderNext(t *testing.T) {
	t.Parallel()

	linkFile().check(t)
	chainFile().check(t)
}

// TestReaderHead checks that a reader goes on after bytes that were read before, at their offset in the file.
func TestReaderHead(t *testing.T) {
	t.Parallel()

	made := linkFile()
	file := slices.Concat([]byte("tag"), made.data)
	reader := NewReader(bytes.NewReader(made.data[4:]), made.data[:4], 3, nil)

	got := collect(t, file, reader.all)
	require.Len(t, got, len(made.given))
	assert.Equal(t, made.given[0]+3, got[0])
}

// TestReaderMoveTo moves to the first and last bytes of each page of a file, in both directions. The parts have to
// start with the first byte of the FLAC stream from there on.
func TestReaderMoveTo(t *testing.T) {
	t.Parallel()

	made := linkFile()
	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)

	var offsets []int64
	for _, start := range append(made.starts, int64(len(made.data))) {
		offsets = append(offsets, max(start-1, 0), start, start+1, start+headerSize+3)
	}

	offsets = append(offsets, offsets...)
	slices.Reverse(offsets[len(offsets)/2:])

	for _, offset := range offsets {
		move(t, reader, file, offset)

		assert.True(t, slices.Equal(made.from(offset), collect(t, made.data, reader.all)), "offset %d", offset)
	}
}

// TestReaderChain moves to every byte of a file with three links. A reader that has read them all goes on from there
// to the end of the file.
func TestReaderChain(t *testing.T) {
	t.Parallel()

	made := chainFile()
	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.all)

	for offset := range int64(len(made.data)) {
		move(t, reader, file, offset)
		assert.Equal(t, made.from(offset), collect(t, made.data, reader.all), "offset %d", offset)
	}
}

// TestReaderConfine moves to every byte of a file with three links. The stream ends with the first or the second one,
// whether the reader has been in the later ones or not. The first page after a move past that end shows it.
func TestReaderConfine(t *testing.T) {
	t.Parallel()

	made := chainFile()

	for last, end := range map[int64]int64{made.given[0]: made.starts[4], made.starts[5]: made.starts[7]} {
		want := made.given[:len(made.given)-len(made.from(end))]

		for _, until := range []int64{last + 1, math.MaxInt64} {
			for offset := range int64(len(made.data)) {
				file := bytes.NewReader(made.data)
				reader := startReader(file)

				collect(t, made.data, func() (Part, error) { return reader.Next(until) })
				reader.Confine(last)
				move(t, reader, file, offset)

				before := min(len(want), len(made.given)-len(made.from(offset)))
				assert.True(t, slices.Equal(want[before:], collect(t, made.data, reader.all)), "offset %d", offset)
				assert.Less(t, reader.pages.offset, max(offset, end)+100, "offset %d", offset)

				reader.Release()
				move(t, reader, file, 0)
				assert.Equal(t, made.given, collect(t, made.data, reader.all), "offset %d", offset)
			}
		}
	}
}

// TestReaderConfineNothing checks that the stream does not end with a link without a FLAC stream, or where the reader
// has met no link.
func TestReaderConfineNothing(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.give("junk")
	made.other(otherSerial, flagFirst, "other")
	made.other(otherSerial, 0, "more")
	made.give("frame")
	made.add(flacSerial, flagFirst, first, mappingSize)

	for _, offset := range []int64{0, made.given[4]} {
		reader := startReader(bytes.NewReader(made.data))
		got := collect(t, made.data, func() (Part, error) { return reader.Next(made.starts[1] + 1) })

		reader.Confine(offset)
		assert.Equal(t, made.given, append(got, collect(t, made.data, reader.all)...))
	}
}

// TestReaderJoins checks which bytes are in the pages of the same link. A damaged page lies between the two links.
func TestReaderJoins(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.give("junk")
	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, "\xff\xf8one", 0)

	end := int64(len(made.data))

	// The CRC of the next page is wrong, and the page has the number of neither link.
	made.add(otherSerial, 0, "damaged", 0)
	made.data[end+checksumAt] ^= 1
	made.add(secondSerial, flagFirst, first, mappingSize)
	made.add(secondSerial, 0, "\xff\xf8two", 0)

	last := int64(len(made.data))

	made.give("a native stream")

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	assert.False(t, reader.Joins(4, 5))
	collect(t, made.data, reader.all)

	for _, tt := range []struct {
		before int64
		after  int64
		want   bool
	}{{4, end - 1, true}, {made.starts[3], last - 1, true}, {3, 4, false}, {end - 1, end, false}, {last - 1, last, false}} {
		assert.Equal(t, tt.want, reader.Joins(tt.before, tt.after), "%d and %d", tt.before, tt.after)
	}

	// The reader still knows the later pages once it has gone back to an earlier one.
	move(t, reader, file, 4)

	_, err := reader.all()
	require.NoError(t, err)
	assert.True(t, reader.Joins(4, end-1))
}

// TestReaderReadAgain checks that Read starts again after a move, although it has bytes left from before.
func TestReaderReadAgain(t *testing.T) {
	t.Parallel()

	file := bytes.NewReader(slices.Concat(
		flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, "\x04tags"),
	))
	reader := startReader(file)

	for range 2 {
		_, err := io.ReadFull(reader, make([]byte, 5))
		require.NoError(t, err)
		move(t, reader, file, 0)
	}

	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, "fLaCinfo\x04tags", string(got))
}

// TestReaderUntil checks that a reader does not go on to a page that starts at an offset or after it.
func TestReaderUntil(t *testing.T) {
	t.Parallel()

	made := chainFile()

	for at, start := range made.starts {
		for _, until := range []int64{start, start + 1} {
			reader := startReader(bytes.NewReader(made.data))
			got := collect(t, made.data, func() (Part, error) { return reader.Next(until) })
			next := append(made.starts, int64(len(made.data)))[at+int(until-start)]

			assert.True(t, slices.Equal(made.given[:len(got)], got), "until %d", until)
			assert.True(t, slices.Equal(made.from(next), collect(t, made.data, reader.all)), "until %d", until)
		}
	}
}

// TestReaderUntilMoved checks that the rest of a page comes after a move into it, although the reader is to stop before
// the target of the move. The page starts before that.
func TestReaderUntilMoved(t *testing.T) {
	t.Parallel()

	made := chainFile()
	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)

	last := made.starts[3] - 1
	move(t, reader, file, last)
	assert.Equal(t, []int64{last}, collect(t, made.data, func() (Part, error) { return reader.Next(made.starts[2] + 1) }))
}

// TestReaderAgain checks that a file gives the same parts after a move to its start, although a checksum has failed
// further on.
func TestReaderAgain(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, "\xff\xf8one", 0)
	made.give("junk")
	// The start of a page that ends inside the next one.
	made.give(string(flactest.OggPacket(flacSerial, 0, strings.Repeat("l", 20))[:headerSize+10]))
	made.add(flacSerial, 0, "\xff\xf8two", 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	for range 2 {
		assert.Equal(t, made.given, collect(t, made.data, reader.all))
		move(t, reader, file, 0)
	}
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

// TestReaderErrors checks that a reader goes on after each error of its source without losing a byte.
func TestReaderErrors(t *testing.T) {
	t.Parallel()

	made := linkFile()
	source := &flakyReader{Reader: iotest.HalfReader(bytes.NewReader(made.data)), failed: false}
	reader := startReader(source)

	got := collect(t, made.data, reader.Metadata)
	assert.Equal(t, made.given, append(got, collect(t, made.data, reader.all)...))

	_, err := startReader(iotest.ErrReader(flactest.ErrBroken)).Read(make([]byte, 1))
	require.ErrorIs(t, err, flactest.ErrBroken)
}

// TestReaderMetadata checks where the metadata ends, and that it leaves out bytes between the pages.
func TestReaderMetadata(t *testing.T) {
	t.Parallel()

	const frame = "\xff\xf8frame"

	flac := string(flactest.OggPacket(flacSerial, flagFirst, first))
	other := string(flactest.OggPacket(otherSerial, flagFirst, "other"))
	tags := string(flactest.OggPacket(flacSerial, 0, "\x04tags"))
	audio := string(flactest.OggPacket(flacSerial, 0, frame))
	broken := []byte(audio)
	broken[checksumAt] ^= 1
	unnamed := []byte(flac)
	unnamed[headerSize+2] ^= 1

	tests := []struct {
		name string
		file []string
		want string
		rest string
	}{
		{"one stream", []string{flac, tags, audio}, "fLaCinfo\x04tags", frame},
		{"two streams", []string{other, flac, tags, audio}, "fLaCinfo\x04tags", frame},
		{"junk", []string{flac, "junk", tags, audio}, "fLaCinfo\x04tags", frame},
		{"damaged audio", []string{flac, tags, string(broken), audio}, "fLaCinfo\x04tags", frame + frame},
		{"no audio", []string{flac, tags}, "fLaCinfo\x04tags", ""},
		{"no pages", []string{"junk"}, "", "junk"},
		{"another stream", []string{other, string(flactest.OggPacket(otherSerial, 0, "more")), flac, audio}, "", "fLaCinfo" + frame},
		{"damaged start", []string{string(broken), flac, audio}, "", frame + "fLaCinfo" + frame},
		{"damaged first page", []string{string(unnamed), tags, audio}, "", string(unnamed[headerSize+1:]) + "\x04tags" + frame},
		{"old mapping", []string{string(flactest.OggPacket(flacSerial, flagFirst, "fLaCinfo")), tags, audio}, "fLaCinfo\x04tags", frame},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := strings.Join(tt.file, "")

			require.NoError(t, iotest.TestReader(startReader(strings.NewReader(file)), []byte(tt.want)))

			reader := startReader(strings.NewReader(file))

			_, err := io.ReadAll(reader)
			require.NoError(t, err)

			offsets := collect(t, []byte(file), reader.all)
			rest := make([]byte, 0, len(offsets))
			for _, offset := range offsets {
				rest = append(rest, file[offset])
			}

			assert.Equal(t, tt.rest, string(rest))
		})
	}
}

// TestReaderMetadataOutside checks metadata that starts outside the pages. It goes on there up to the first page of a
// stream, in parts of any size. In that stream, bytes outside the pages are left out again.
func TestReaderMetadataOutside(t *testing.T) {
	t.Parallel()

	const junk = "OggSjunk, then fLaC and more of it"
	file := junk + string(flactest.OggPacket(flacSerial, flagFirst, first)) + "other junk" +
		string(flactest.OggPacket(flacSerial, 0, "\x04tags")) + string(flactest.OggPacket(flacSerial, 0, "\xff\xf8frame"))

	for _, source := range []io.Reader{strings.NewReader(file), iotest.OneByteReader(strings.NewReader(file))} {
		reader := startReader(source)

		assert.Empty(t, collect(t, []byte(file), reader.Metadata))

		part, err := reader.all()
		require.NoError(t, err)
		assert.Len(t, collect(t, []byte(file), reader.Metadata), len(junk)-len(part.Data))

		part, err = reader.all()
		require.NoError(t, err)
		assert.Equal(t, first[mappingSize:], string(part.Data))
		assert.Len(t, collect(t, []byte(file), reader.Metadata), len("\x04tags"))
		assert.Equal(t, int64(len("other junk")), reader.Omitted())
		assert.Len(t, collect(t, []byte(file), reader.all), len("\xff\xf8frame"))
		assert.Zero(t, reader.Omitted())
	}
}

// TestReaderDamagedAudio checks a file whose first stream has a frame only in a damaged page. The metadata ends before that
// page. No byte from there on is lost, and the first page after it starts the next stream. Without a frame there, the
// damaged page can be the first one of another stream, so the first page after it belongs to the same link.
func TestReaderDamagedAudio(t *testing.T) {
	t.Parallel()

	const lost = "damaged"

	file := slices.Concat(
		flactest.OggPacket(flacSerial, flagFirst, first), []byte(lost),
		flactest.OggPacket(otherSerial, flagFirst, first), flactest.OggPacket(otherSerial, 0, "\xff\xf8frame"),
	)

	reader := NewReader(bytes.NewReader(file), nil, 0, func(data []byte, _ bool) (int, bool) { return 0, string(data) == lost })

	assert.Len(t, collect(t, file, reader.Metadata), len(first)-mappingSize)
	assert.Len(t, collect(t, file, reader.all), len(lost)+len(first)-mappingSize+len("\xff\xf8frame"))

	other := slices.Concat(
		flactest.OggPacket(flacSerial, flagFirst, first), []byte(lost),
		flactest.OggPacket(otherSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, "\x04tags"),
	)

	assert.Len(t, collect(t, other, startReader(bytes.NewReader(other)).Metadata), len(first)-mappingSize+len("\x04tags"))
}
