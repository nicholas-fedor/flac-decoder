// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFind checks where a page is found, and where the search of a longer window starts again when none is.
func TestFind(t *testing.T) {
	t.Parallel()

	// at is where the page starts, or where the search of a longer window starts again.
	tests := []struct {
		window string
		at     int
		found  bool
	}{
		{"", 0, false},
		{"OggS\x00", 0, true},
		{"other OggS\x00OggS\x00", 6, true},
		{"OggS\x01OggS\x00", 5, true},
		{"other OggS", 6, false},
		{"other OgO", 8, false},
		{"Og", 0, false},
		{"other bytes", 11, false},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.window), func(t *testing.T) {
			t.Parallel()

			at, found := Find([]byte(tt.window))
			assert.Equal(t, tt.at, at)
			assert.Equal(t, tt.found, found)
		})
	}
}

// TestPage checks what the first bytes of a page show, and which of its bytes belong to a FLAC stream.
func TestPage(t *testing.T) {
	t.Parallel()

	const head = "\x7fFLAC\x01\x00\x00\x01"

	// Each field after flags holds what the method with its name gives.
	tests := []struct {
		name   string
		body   string
		flags  byte
		audio  string
		maps   bool
		shows  bool
		starts bool
	}{
		{"first page", head + "fLaC", flagFirst, "fLaC", true, true, false},
		{"first page without its flag", head + "fLaC", 0, "fLaC", true, true, false},
		{"first page cut short", head[:8], flagFirst, head[:8], false, false, false},
		{"other version", "\x7fFLAC\x02\x00\x00\x01fLaC", flagFirst, "\x7fFLAC\x02\x00\x00\x01fLaC", false, false, false},
		{"rest of a packet", head + "fLaC", flagContinued, head + "fLaC", false, false, false},
		{"marker", "fLaC\x00", flagFirst, "fLaC\x00", false, true, false},
		{"rest of a packet with a marker", "fLaC\x00", flagContinued, "fLaC\x00", false, false, false},
		{"frame", "\xff\xf8", 0, "\xff\xf8", false, true, true},
		{"frame with a variable block size", "\xff\xf9", 0, "\xff\xf9", false, true, true},
		{"rest of a frame", "\xff\xf8", flagContinued, "\xff\xf8", false, false, false},
		{"part of a sync code", "\xff", 0, "\xff", false, false, false},
		{"other sync code", "\xff\xfa", 0, "\xff\xfa", false, false, false},
		{"other bytes", "\x04abc", 0, "\x04abc", false, false, false},
		{"nothing", "", 0, "", false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			next := page{segments: []byte{byte(len(tt.body))}, body: []byte(tt.body), end: 0, size: 0, serial: 0, flags: tt.flags, intact: true, stray: false}

			assert.Equal(t, tt.audio, string(next.audio()))
			assert.Equal(t, tt.maps, next.maps())
			assert.Equal(t, tt.shows, next.shows())
			assert.Equal(t, tt.starts, next.starts())
		})
	}
}

// TestPageShows checks a page that goes on with a packet. It shows a FLAC stream when a later packet starts as a
// frame, and not when only a segment or the end of the page does.
func TestPageShows(t *testing.T) {
	t.Parallel()

	const frame = "\xff\xf8frame"

	full := strings.Repeat("a", maxSegments)

	// segments holds the sizes of the segments, and want reports whether the page shows a FLAC stream.
	tests := []struct {
		name     string
		segments []byte
		body     string
		want     bool
	}{
		{"second packet", []byte{3, 7}, "end" + frame, true},
		{"third packet", []byte{3, 0, 7}, "end" + frame, true},
		{"packet after a full segment", []byte{255, 0, 7}, full + frame, true},
		{"second segment of a packet", []byte{255, 7}, full + frame, false},
		{"rest of a packet", []byte{7}, frame, false},
		{"cut page", []byte{3, 7}, "end\xff", false},
		{"page cut before the packet", []byte{30, 7}, "end", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			next := page{
				segments: tt.segments, body: []byte(tt.body), end: 0, size: 0, serial: 0, flags: flagContinued, intact: true,
				stray: false,
			}

			assert.Equal(t, tt.want, next.shows())
		})
	}
}
