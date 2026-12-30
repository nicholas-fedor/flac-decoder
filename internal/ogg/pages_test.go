// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestPagesCheckedOnce checks that a page start among bytes whose checksum has failed costs no other checksum,
// unless a page comes right after it.
func TestPagesCheckedOnce(t *testing.T) {
	t.Parallel()

	whole := string(flactest.OggPacket(flacSerial, 0, "body"))

	// after is what follows the page, and checked reports whether its checksum is computed.
	for after, checked := range map[string]bool{"other": false, "OggS": true} {
		t.Run(after, func(t *testing.T) {
			t.Parallel()

			cut := startReader(strings.NewReader(whole + after)).pages
			cut.checked = 1

			next, err := cut.next()
			require.NoError(t, err)
			assert.Equal(t, checked, next.intact)
			assert.Equal(t, checked, cut.mirror != [mirrorSize]byte{})
		})
	}
}

// TestPagesCutHeader reads bytes outside the pages in pieces of every size. A frame header among them always starts a
// run of its own, and so does one that the next page or the end of the file cuts. Other bytes with the same sync code
// never count as a frame, wherever a read ends inside them.
func TestPagesCutHeader(t *testing.T) {
	t.Parallel()

	const other = "\xff\xf8other"

	before, after := strings.Repeat("b", headerSize), strings.Repeat("a", headerSize)
	page := string(flactest.OggPacket(flacSerial, 0, "body"))

	// The runs with a frame are the bytes that the reader gives from it up to the next page or the end.
	tests := []struct {
		name string
		data string
		want string
	}{
		{"a header", before + header + after, header + after},
		{"other bytes", before + other + after, ""},
		{"other bytes before a header", before + other + header + after, header + after},
		{"two headers", before + header + header + after, header + header + after},
		{"a header that the end cuts", before + header[:3], header[:3]},
		{"few bytes before a header that the end cuts", "few" + header[:3], header[:3]},
		{"a header that a page cuts", before + header[:3] + page, header[:3]},
		{"one byte at the end", before + header[:1], ""},
		{"one byte before a page", before + header[:1] + page, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for size := 1; size <= len(tt.data); size++ {
				source := &flactest.HiccupFile{Reader: bytes.NewReader([]byte(tt.data)), Left: 0, Size: size}
				cut := NewReader(source, nil, 0, findHeader).pages

				var got string

				for {
					next, err := cut.next()
					if err != nil {
						require.ErrorIs(t, err, io.EOF)

						break
					}

					if next.stray && (next.framed || got != "") {
						got += string(next.body)
					}

					cut.used = next.size
				}

				assert.Equal(t, tt.want, got, "reads of %d bytes", size)
			}
		})
	}
}

// TestPagesGrow checks how much a reader of the metadata asks its source for. Small pages take little, and a page that
// needs more comes whole, with the bytes that were read before it. A reader of the audio starts with full reads.
func TestPagesGrow(t *testing.T) {
	t.Parallel()

	// Metadata gives the first page of a stream with the native marker before it reads the next one.
	info := flactest.OggPacket(flacSerial, flagFirst, marker+"info")
	picture := flactest.OggPacket(flacSerial, 0, strings.Repeat("p", maxSegments*maxSegments))
	data := slices.Concat(info, picture, picture)

	// reads decides how many bytes the source gives at once.
	for name, reads := range map[string]func(io.Reader) io.Reader{
		"whole": func(source io.Reader) io.Reader { return source }, "bytes": iotest.OneByteReader,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := bytes.NewReader(data)
			reader := startReader(reads(file))

			part, err := reader.Metadata()
			require.NoError(t, err)
			assert.Equal(t, first[mappingSize:], string(part.Data))
			assert.LessOrEqual(t, len(data)-file.Len(), metadataReadSize)

			for range 2 {
				part, err = reader.Metadata()
				require.NoError(t, err)
				assert.Equal(t, picture[len(picture)-maxSegments*maxSegments:], part.Data)
				assert.Equal(t, ReadSize, reader.pages.buffer.Size())
			}
		})
	}

	file := bytes.NewReader(data)

	_, err := NewReader(file, nil, 0, findHeader).Metadata()
	require.NoError(t, err)
	assert.Equal(t, ReadSize, len(data)-file.Len())
}

// TestPagesHeaderLikePage ends the metadata at a frame header whose last byte can start a page, for every read size. The
// audio then has every byte from the header on. One case has the text of a page with a wrong version before the header.
func TestPagesHeaderLikePage(t *testing.T) {
	t.Parallel()

	const like = "\xff\xf8headeO"

	// find takes these bytes for a whole frame header.
	find := func(data []byte, ended bool) (int, bool) {
		return findHeader(bytes.ReplaceAll(data, []byte(like), []byte(header)), ended)
	}

	start, after := flactest.OggPacket(flacSerial, flagFirst, first), strings.Repeat("a", headerSize)

	for _, before := range []string{"", "b", Capture + "\x01"} {
		data := slices.Concat(start, []byte(before+like+after))

		for size := 1; size <= len(data); size++ {
			source := &flactest.HiccupFile{Reader: bytes.NewReader(data), Left: 0, Size: size}
			reader := NewReader(source, nil, 0, find)

			part, err := reader.Metadata()
			require.NoError(t, err)
			assert.Len(t, part.Data, len(first)-mappingSize)

			_, err = reader.Metadata()
			require.ErrorIs(t, err, io.EOF)

			var got []byte

			for part, err = reader.all(); err == nil; part, err = reader.all() {
				got = append(got, part.Data...)
			}

			require.ErrorIs(t, err, io.EOF)
			assert.Equal(t, like+after, string(got), "%q before, reads of %d bytes", before, size)
		}

		// The header alone ends the metadata, without the bytes after it.
		broken := io.MultiReader(bytes.NewReader(data[:len(data)-len(after)]), iotest.ErrReader(flactest.ErrBroken))
		reader := NewReader(broken, nil, 0, find)

		_, err := reader.Metadata()
		require.NoError(t, err)

		_, err = reader.Metadata()
		require.ErrorIs(t, err, io.EOF, "%q before", before)
	}
}

// TestPagesShortGap reads bytes before a page of which a failing source gives only the start. They come without the rest
// of its header. The first byte of a sync code alone shows no frame.
func TestPagesShortGap(t *testing.T) {
	t.Parallel()

	for _, gap := range []string{"b", "\xff", "bytes\xff"} {
		source := io.MultiReader(strings.NewReader(gap+Capture+version), iotest.ErrReader(flactest.ErrBroken))
		cut := NewReader(source, nil, 0, findHeader).pages

		var got []byte

		next, err := cut.next()
		for ; err == nil; next, err = cut.next() {
			assert.True(t, next.stray)
			assert.False(t, next.framed)

			got = append(got, next.body...)
			cut.used = next.size
		}

		require.ErrorIs(t, err, flactest.ErrBroken)
		assert.Equal(t, gap, string(got))
	}
}

// TestPagesShortHeader ends the metadata at a frame header that a failing source gives little or nothing after, however
// many other bytes come between the last page and it. The header is whole, or the start of a page cuts it. It shows
// without the bytes that a page would need.
func TestPagesShortHeader(t *testing.T) {
	t.Parallel()

	start := flactest.OggPacket(flacSerial, flagFirst, first)

	// frame is what the source gives of the header, and after is what follows that.
	tests := []struct {
		name  string
		frame string
		after string
	}{
		{"a whole header", header, ""},
		{"a header that a page cuts", header[:3], Capture + version},
		{"two bytes before a page", header[:2], Capture + version},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for _, between := range []int{0, 1, headerSize - len(header), headerSize - 1, headerSize, 2 * headerSize} {
				data := slices.Concat(start, bytes.Repeat([]byte("b"), between), []byte(tt.frame+tt.after))

				for _, source := range []io.Reader{bytes.NewReader(data), iotest.OneByteReader(bytes.NewReader(data))} {
					reader := NewReader(io.MultiReader(source, iotest.ErrReader(flactest.ErrBroken)), nil, 0, findHeader)

					part, err := reader.Metadata()
					require.NoError(t, err, "%d bytes between", between)
					assert.Len(t, part.Data, len(first)-mappingSize)

					// The end stays the same when it is read again, and the audio goes on with the header.
					for range 2 {
						_, err = reader.Metadata()
						require.ErrorIs(t, err, io.EOF, "%d bytes between", between)
					}

					part, err = reader.all()
					require.NoError(t, err)
					assert.Equal(t, tt.frame, string(part.Data))

					_, err = reader.all()
					require.ErrorIs(t, err, flactest.ErrBroken)
				}
			}
		})
	}
}

// TestPagesSlowTail checks bytes outside the pages before a source that fails. All of them come before the error, except
// those at the end that can start a page or a frame.
func TestPagesSlowTail(t *testing.T) {
	t.Parallel()

	// held is how many bytes at the end can start a page or a frame.
	for name, tt := range map[string]struct {
		tail string
		held int
	}{
		"other bytes":               {"tail", 0},
		"one byte":                  {"t", 0},
		"the start of a page":       {"tailOgg", 3},
		"the start of a frame":      {"tail" + header[:3], 3},
		"a page start in a header":  {"tail" + header[:2] + "O", 3},
		"after a whole frame start": {header + "tail", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := string(flactest.OggPacket(flacSerial, flagFirst, first)) + tt.tail

			for _, source := range []io.Reader{strings.NewReader(data), iotest.OneByteReader(strings.NewReader(data))} {
				reader := NewReader(io.MultiReader(source, iotest.ErrReader(flactest.ErrBroken)), nil, 0, findHeader)

				var got []byte

				for {
					part, err := reader.all()
					if err != nil {
						require.ErrorIs(t, err, flactest.ErrBroken)

						break
					}

					got = append(got, part.Data...)
				}

				assert.Equal(t, first[mappingSize:]+tt.tail[:len(tt.tail)-tt.held], string(got))
			}
		})
	}
}

// TestPagesDamage damages a byte of a page. The page still gives its body, or all of its bytes when the damage
// hides where it ends. It is only lost when it seems to belong to the other stream.
func TestPagesDamage(t *testing.T) {
	t.Parallel()

	const body = "\xff\xf8frame"

	// at is the place of the damaged byte, and change holds the bits that flip in it. want tells what the reader gives
	// of the page.
	tests := []struct {
		name   string
		at     int
		change byte
		want   string
	}{
		{"capture", 0, 1, "whole"},
		{"version", 4, 1, "whole"},
		{"flags", flagsAt, flagFirst, "body"},
		{"position", 6, 1, "body"},
		{"serial number", serialAt, 0x40, "body"},
		{"serial number of the other stream", serialAt, flacSerial ^ otherSerial, "nothing"},
		{"sequence number", 18, 1, "body"},
		{"checksum", checksumAt, 1, "body"},
		{"number of segments", segmentsAt, 1, "whole"},
		{"size of a segment", headerSize, 1, "whole"},
		{"body", headerSize + 4, 1, "body"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			made := new(madeFile)

			made.other(otherSerial, flagFirst, "other")
			made.add(flacSerial, flagFirst, first, mappingSize)

			switch tt.want {
			case "whole":
				made.give(string(flactest.OggPacket(flacSerial, 0, body)))
			case "body":
				made.add(flacSerial, 0, body, 0)
			default:
				made.other(flacSerial, 0, body)
			}

			page := made.data[len(made.data)-headerSize-1-len(body):]
			page[tt.at] ^= tt.change

			made.add(flacSerial, 0, "\xff\xf8next", 0)
			made.check(t)
		})
	}
}

// TestPagesFalse checks bytes that read as the start of a page that ends inside a later one or after the end of
// the file. The bytes are given, and so is every page after them.
func TestPagesFalse(t *testing.T) {
	t.Parallel()

	for _, size := range []int{60, 1000} {
		made := new(madeFile)

		made.add(flacSerial, flagFirst, first, mappingSize)
		made.give(string(flactest.OggPacket(flacSerial, 0, strings.Repeat("l", size))[:headerSize+10]))

		for range 3 {
			made.add(flacSerial, 0, "\xff\xf8frame", 0)
		}

		made.check(t)
	}
}
