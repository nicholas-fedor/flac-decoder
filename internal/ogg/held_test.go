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

// TestReaderBrokenOff checks the metadata of a file whose first FLAC stream breaks off after its first page. It is that
// of the second one, also when the source fails before every read. A first page after which the metadata can end is given
// at once.
func TestReaderBrokenOff(t *testing.T) {
	t.Parallel()

	const second, last = mapping + "\x00\x00\x00" + marker + "more", mapping + "\x00\x00\x00" + marker + "\x80nfo"

	// start is the body of the first page, and want is the metadata that the reader gives.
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
				assert.Equal(t, tt.want, collectBytes(t, file, startReader(source).Metadata))
			}
		})
	}
}

// TestReaderBrokenOffLater checks a stream that breaks off after its first page in a later link. The start of the next
// one comes in its place. A reader that goes back gives the whole first page of that one, or the rest of it after a move
// into the page.
func TestReaderBrokenOffLater(t *testing.T) {
	t.Parallel()

	const second = mapping + "\x00\x00\x00" + marker + "\x80ore, up to a block after STREAMINFO in the same page"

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

// TestReaderRenewed checks where the metadata of a stream that has broken off after more than its first page ends. That
// is before the first page of the next stream, or before another copy of its own, and the metadata starts again there.
func TestReaderRenewed(t *testing.T) {
	t.Parallel()

	start, tags := flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, "\x04tags")
	next := slices.Concat(
		flactest.OggPacket(secondSerial, flagFirst, first), flactest.OggPacket(secondSerial, 0, "\x04more"),
		flactest.OggPacket(secondSerial, 0, audio),
	)

	// want holds the metadata of each stream that the reader gives.
	for name, tt := range map[string]struct {
		file []byte
		want []string
	}{
		"another stream":  {slices.Concat(start, tags, next), []string{"fLaCinfo\x04tags", "fLaCinfo\x04more"}},
		"the same stream": {slices.Concat(start, tags, start, tags), []string{"fLaCinfo\x04tags", "fLaCinfo\x04tags"}},
		"a damaged first page": {
			slices.Concat(flactest.Damaged(start), next), []string{first[mappingSize:len(first)-1] + "n", "fLaCinfo\x04more"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			reader := startReader(bytes.NewReader(tt.file))

			for index, want := range tt.want {
				var start Part

				if index > 0 {
					part, err := reader.all()
					require.NoError(t, err)

					start = part
				}

				assert.Equal(t, want, string(start.Data)+collectBytes(t, tt.file, reader.Metadata))
			}
		})
	}
}

// TestReaderReplacedLate checks a stream that breaks off after the reader has given its first page, since the metadata
// can end there or other bytes follow it. The start of the next one comes after it, as complete metadata. It is that in
// the last copy of the first page.
func TestReaderReplacedLate(t *testing.T) {
	t.Parallel()

	const (
		last  = mapping + "\x00\x00\x00" + marker + "\x80nfo"
		older = mapping + "\x00\x00\x00" + marker + "older, with as many bytes as STREAMINFO has"
		newer = mapping + "\x00\x00\x00" + marker + "newer, with as many bytes as STREAMINFO has"
	)

	next := slices.Concat(
		flactest.OggPacket(secondSerial, flagFirst, older), flactest.OggPacket(secondSerial, flagFirst, newer),
		flactest.OggPacket(secondSerial, 0, "\x04tags"), flactest.OggPacket(secondSerial, 0, audio),
	)
	want := []byte(newer[mappingSize:][:StartSize])
	want[len(marker)] |= lastBlock

	// start is the stream that breaks off.
	for name, start := range map[string][]byte{
		"the last block": flactest.OggPacket(flacSerial, flagFirst, last),
		"other bytes":    append(flactest.OggPacket(flacSerial, flagFirst, first), "other"...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			reader := startReader(bytes.NewReader(slices.Concat(start, next)))

			var parts []string

			for {
				part, err := reader.all()
				if err != nil {
					require.Equal(t, io.EOF, err)

					break
				}

				parts = append(parts, string(part.Data))
			}

			require.GreaterOrEqual(t, len(parts), 3)
			assert.Equal(t, []string{string(want), audio}, parts[len(parts)-2:])
			assert.True(t, reader.Skipped())
		})
	}
}

// TestReaderSkipped checks which metadata lacks the blocks after STREAMINFO, since the reader has gone past them. A move
// and the first page of a later stream forget it.
func TestReaderSkipped(t *testing.T) {
	t.Parallel()

	start, tags := flactest.OggPacket(flacSerial, flagFirst, first), flactest.OggPacket(flacSerial, 0, "\x04tags")
	next := slices.Concat(flactest.OggPacket(secondSerial, flagFirst, first), flactest.OggPacket(secondSerial, 0, audio))

	// want reports whether the metadata lacks blocks.
	for name, tt := range map[string]struct {
		file []byte
		want bool
	}{"a first page": {slices.Concat(start, next), true}, "all metadata": {slices.Concat(start, tags, next), false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			source := bytes.NewReader(tt.file)
			reader := startReader(source)

			assert.False(t, reader.Skipped())
			collect(t, tt.file, reader.Metadata)
			assert.Equal(t, tt.want, reader.Skipped())

			move(t, reader, source, 0)
			assert.False(t, reader.Skipped())

			// Only the first one of these pages is held until the reader knows whether its stream goes on.
			for _, later := range []string{first, mapping + "\x00\x00\x00" + marker + "\x80nfo", marker + "info"} {
				reader = startReader(bytes.NewReader(slices.Concat(
					tt.file, flactest.OggPacket(flacSerial, flagFirst, later), flactest.OggPacket(flacSerial, 0, audio),
				)))

				collect(t, tt.file, reader.Metadata)

				parts := make([]string, 0, 4)

				for part, err := reader.all(); err == nil; part, err = reader.all() {
					// The audio of the second stream says nothing of a later one.
					if len(parts) == 0 && tt.want {
						assert.True(t, reader.Skipped())
					}

					parts = append(parts, string(part.Data))
				}

				assert.Equal(t, []string{strings.TrimPrefix(later, first[:mappingSize]), audio}, parts[len(parts)-2:])
				assert.False(t, reader.Skipped())
			}
		})
	}
}

// TestReaderReplacedUntil checks the start of a stream that takes the place of one with more metadata. The reader gives it
// when its page starts before the limit, although its first byte comes after that.
func TestReaderReplacedUntil(t *testing.T) {
	t.Parallel()

	const second = mapping + "\x00\x00\x00" + marker + "\x00\x00\x00\x22, with as many bytes as STREAMINFO"

	begun := flactest.OggPacket(flacSerial, flagFirst, first)
	file := slices.Concat(
		begun, []byte("other"), flactest.OggPacket(secondSerial, flagFirst, second), flactest.OggPacket(secondSerial, 0, audio),
	)
	start := int64(len(begun) + len("other"))

	for until, want := range map[int64]error{start: io.EOF, start + 1: nil} {
		reader := startReader(bytes.NewReader(file))

		// The other bytes show that the first page counts.
		_, err := reader.all()
		require.NoError(t, err)

		// Metadata then finds the other stream, and leaves its start to Next.
		collect(t, file, reader.Metadata)
		require.NotEmpty(t, reader.held.Data)

		_, err = reader.Next(until)
		assert.Equal(t, want, err, "until %d", until-start)
	}
}
