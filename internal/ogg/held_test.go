// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"math"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestReaderBrokenOff checks the metadata of a file whose first FLAC stream breaks off after its first page. It is that
// of the second one, also when the source fails before every read. A first page after which the metadata can end is given
// at once.
func TestReaderBrokenOff(t *testing.T) {
	t.Parallel()

	const second, last = mapping + "\x00\x00\x00" + marker + "more", mapping + "\x00\x00\x00" + marker + "\x80nfo"

	for name, tt := range map[string]struct {
		start string
		want  string
	}{
		"more metadata to come": {first, second[mappingSize:]}, "the last block": {last, last[mappingSize:]},
		"the native marker": {marker + "info", marker + "info"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(
				flactest.OggPacket(flacSerial, flagFirst, tt.start), flactest.OggPacket(secondSerial, flagFirst, second),
				flactest.OggPacket(secondSerial, 0, "\x04tags"), flactest.OggPacket(secondSerial, 0, audio),
			)

			for _, source := range []io.Reader{
				bytes.NewReader(file), &flakyReader{Reader: bytes.NewReader(file), failed: false},
			} {
				offsets := collect(t, file, startReader(source).Metadata)

				got := make([]byte, 0, len(offsets))
				for _, offset := range offsets {
					got = append(got, file[offset])
				}

				assert.Equal(t, tt.want, string(got))
			}
		})
	}
}

// TestReaderBrokenOffLater checks a stream that breaks off after its first page in a later link. The start of the next
// one comes in its place. A reader that goes back gives the whole first page of that one, or the rest of it after a move
// into the page.
func TestReaderBrokenOffLater(t *testing.T) {
	t.Parallel()

	const second = mapping + "\x00\x00\x00" + marker + "more, up to a block after STREAMINFO in the same page"

	song := slices.Concat(flactest.OggPacket(otherSerial, flagFirst, first), flactest.OggPacket(otherSerial, 0, audio))
	broken := flactest.OggPacket(flacSerial, flagFirst, first)
	next := flactest.OggPacket(secondSerial, flagFirst, second)
	file := slices.Concat(song, broken, next, flactest.OggPacket(secondSerial, 0, audio))

	source := bytes.NewReader(file)
	reader := startReader(source)
	start := int64(len(song) + len(broken) + len(next) - len(second) + mappingSize)

	offsets := collect(t, file, reader.all)
	require.Len(t, offsets, len(first)-mappingSize+StartSize+2*len(audio))
	assert.Equal(t, start, offsets[len(first)-mappingSize+len(audio)])

	for _, inside := range []int64{0, 10} {
		move(t, reader, source, start+inside)

		offsets = collect(t, file, reader.all)
		require.Len(t, offsets, len(second)-mappingSize-int(inside)+len(audio))
		assert.Equal(t, start+inside, offsets[0])
	}
}

// TestReaderHeldAtEnd checks a file that ends after the first page of its FLAC stream. The metadata still has that page.
func TestReaderHeldAtEnd(t *testing.T) {
	t.Parallel()

	file := flactest.OggPacket(flacSerial, flagFirst, first)

	assert.Len(t, collect(t, file, startReader(bytes.NewReader(file)).Metadata), len(first)-mappingSize)
}

// TestReaderHeldUntil checks a search that stops right after the first page of a FLAC stream. It still gives that page.
func TestReaderHeldUntil(t *testing.T) {
	t.Parallel()

	page := flactest.OggPacket(flacSerial, flagFirst, first)
	reader := startReader(bytes.NewReader(slices.Concat(page, flactest.OggPacket(flacSerial, 0, audio))))

	part, err := reader.Next(int64(len(page)))
	require.NoError(t, err)
	assert.Equal(t, first[mappingSize:], string(part.Data))

	_, err = reader.Next(int64(len(page)))
	assert.Equal(t, io.EOF, err)
}

// TestReaderHeldPast checks a search with a limit before the held page, after the source has failed right behind it. The
// search ends without the page. One with a limit inside the page then gives it.
func TestReaderHeldPast(t *testing.T) {
	t.Parallel()

	song := slices.Concat(flactest.OggPacket(otherSerial, flagFirst, first), flactest.OggPacket(otherSerial, 0, audio))
	file := slices.Concat(song, flactest.OggPacket(flacSerial, flagFirst, first))
	start := int64(len(song))

	reader := startReader(io.MultiReader(bytes.NewReader(file), iotest.ErrReader(flactest.ErrBroken)))

	var err error
	for err == nil {
		_, err = reader.Next(math.MaxInt64)
	}

	require.ErrorIs(t, err, flactest.ErrBroken)

	_, err = reader.Next(start)
	require.Equal(t, io.EOF, err)

	part, err := reader.Next(start + 1)
	require.NoError(t, err)
	assert.Equal(t, first[mappingSize:], string(part.Data))
}

// TestReaderHeldMove checks a move after the source has failed right behind the held page. The error that Read has yet to
// give belongs to the place before the move, so Read goes on from the new one.
func TestReaderHeldMove(t *testing.T) {
	t.Parallel()

	page := flactest.OggPacket(flacSerial, flagFirst, first)
	reader := startReader(io.MultiReader(bytes.NewReader(page), iotest.ErrReader(flactest.ErrBroken)))

	got := make([]byte, len(first)-mappingSize)
	_, err := io.ReadFull(reader, got)
	require.NoError(t, err)

	file := bytes.NewReader(slices.Concat(page, flactest.OggPacket(flacSerial, 0, "\x04tags")))
	reader.pages.source = file

	move(t, reader, file, 0)

	got, err = io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, first[mappingSize:]+"\x04tags", string(got))
}
