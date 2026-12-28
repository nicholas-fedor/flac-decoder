// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestPagesCheckedOnce checks that a page start among bytes whose checksum has failed costs no other checksum,
// unless a page comes right after it.
func TestPagesCheckedOnce(t *testing.T) {
	t.Parallel()

	whole := string(flactest.OggPacket(flacSerial, 0, "body"))

	for after, checked := range map[string]bool{"other": false, "OggS": true} {
		cut := startReader(strings.NewReader(whole + after)).pages
		cut.checked = 1

		next, err := cut.next()
		require.NoError(t, err)
		assert.Equal(t, checked, next.intact)
		assert.Equal(t, checked, cut.mirror != [mirrorSize]byte{})
	}
}

// TestPagesCutHeader reads bytes outside the pages in pieces of every size. A frame header among them always starts a
// run of its own, and so does one that the next page or the end of the file cuts. Other bytes with the same sync code
// never count as a frame, wherever a read ends inside them.
func TestPagesCutHeader(t *testing.T) {
	t.Parallel()

	const (
		header = "\xff\xf8header"
		other  = "\xff\xf8other"
	)

	before, after := strings.Repeat("b", headerSize), strings.Repeat("a", headerSize)
	page := string(flactest.OggPacket(flacSerial, 0, "body"))

	// find takes only the bytes of the header for one, as a checksum would. Its first byte alone shows none.
	find := func(data []byte) (int, bool) {
		for at := range data {
			if rest := string(data[at:]); strings.HasPrefix(rest, header) || strings.HasPrefix(header, rest) {
				return at, len(rest) > 1
			}
		}

		return len(data), false
	}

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
		{"a header that a page cuts", before + header[:3] + page, header[:3]},
		{"one byte at the end", before + header[:1], ""},
		{"one byte before a page", before + header[:1] + page, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for size := 1; size <= len(tt.data); size++ {
				source := &flactest.HiccupFile{Reader: bytes.NewReader([]byte(tt.data)), Left: 0, Size: size}
				cut := NewReader(source, nil, 0, find).pages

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

// TestPagesDamage damages a byte of a page. The page still gives its body, or all of its bytes when the damage
// hides where it ends. It is only lost when it seems to belong to the other stream.
func TestPagesDamage(t *testing.T) {
	t.Parallel()

	const body = "\xff\xf8frame"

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
