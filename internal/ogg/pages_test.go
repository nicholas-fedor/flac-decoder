// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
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

// TestPagesCutHeader ends a read after the first byte of a frame header outside the pages. The header stays whole, so
// that one run holds both bytes of its sync code.
func TestPagesCutHeader(t *testing.T) {
	t.Parallel()

	before, header := strings.Repeat("b", headerSize), "\xff\xf8"+strings.Repeat("h", headerSize)

	cut := startReader(io.MultiReader(strings.NewReader(before+header[:1]), strings.NewReader(header[1:]))).pages

	for _, want := range []string{before, header} {
		next, err := cut.next()
		require.NoError(t, err)
		assert.True(t, next.stray)
		assert.Equal(t, want, string(next.body))

		cut.used = next.size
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
