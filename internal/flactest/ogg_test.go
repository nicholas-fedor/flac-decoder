// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestOggPageBytes checks where each field lands in a page.
func TestOggPageBytes(t *testing.T) {
	t.Parallel()

	page := OggPage{
		Segments: []byte{2, 1}, Body: []byte("abc"), Granule: 0x102, Serial: 0x304, Sequence: 0x506, Flags: OggLast,
	}.Bytes()

	assert.Equal(t, "OggS\x00\x04\x02\x01\x00\x00\x00\x00\x00\x00\x04\x03\x00\x00\x06\x05\x00\x00", string(page[:22]))
	assert.Equal(t, "\x02\x02\x01abc", string(page[26:]))
	assert.NotZero(t, page[22:26])
}

// TestOggStreamPages checks the pages of a stream whose frames share a page, end with one and go on in the
// next one.
func TestOggStreamPages(t *testing.T) {
	t.Parallel()

	head := Stream(Block{Type: TypeApplication, Body: []byte("test")}, Block{Type: TypePadding, Body: []byte{0}})
	first := []byte(strings.Repeat("a", 255))
	second := []byte(strings.Repeat("b", 600))
	third := []byte("c")
	pages := OggStream{Segments: 2, Serial: 7}.Pages(head, first, second, third)

	want := []OggPage{
		{Segments: []byte{21}, Body: append([]byte("\x7fFLAC\x01\x00\x00\x00"), head[:12]...), Flags: OggFirst},
		{Segments: []byte{5}, Body: head[12:]},
		{Segments: []byte{255, 0}, Body: first},
		{Segments: []byte{255, 255}, Body: second[:510], Granule: math.MaxUint64},
		{Segments: []byte{90, 1}, Body: slices.Concat(second[510:], third), Flags: OggContinued | OggLast},
	}

	assert.Len(t, pages, len(want))

	for at, page := range want {
		page.Serial, page.Sequence = 7, uint32(at)

		assert.Equal(t, page.Bytes(), pages[at], "page %d", at)
	}

	file, stream := slices.Concat(pages...), slices.Concat(head, first, second, third)
	places := OggPlaces(pages)

	assert.Len(t, places, len(stream))

	for at, place := range places {
		assert.Equal(t, stream[at], file[place], "byte %d", at)
	}
}

// TestOggPacket checks the pages of a packet that is empty, one that ends with a full segment and one that is larger
// than a page.
func TestOggPacket(t *testing.T) {
	t.Parallel()

	for size, segments := range map[int]string{0: "\x00", 255: "\xff\x00", 70_000: strings.Repeat("\xff", 255)} {
		packet := strings.Repeat("a", size)
		page := OggPage{Segments: []byte(segments), Body: []byte(packet[:min(size, 65_025)]), Serial: 7, Flags: OggFirst}

		if size > len(page.Body) {
			page.Granule = math.MaxUint64
		}

		assert.Equal(t, page.Bytes(), OggPacket(7, OggFirst, packet), "%d bytes", size)
	}
}

// TestOggDecoy checks that the page holds a whole frame, which does not start where the packet does.
func TestOggDecoy(t *testing.T) {
	t.Parallel()

	page := OggDecoy(OggFirst)

	assert.Equal(t, OggPacket(OtherSerial, OggFirst, string(page[28:])), page)
	assert.Zero(t, page[28])
	assert.Zero(t, CRC16(page[29:]))
}

// TestOggVideo checks which pages of the streams and of the video a file has, and that every stream but the last one
// lacks its last page.
func TestOggVideo(t *testing.T) {
	t.Parallel()

	info, frames := FixedInfo(16, 0), FixedRecording(1, 2, 10, 16).Frames
	pages := OggStream{Segments: 8, Serial: FLACSerial}.Pages(info, frames...)
	last := len(pages) - 1

	video := func(stream, page int) int { return 100 * stream * page }

	want := slices.Concat(OggDecoy(OggFirst), slices.Concat(pages[:last]...), OggDecoy(OggFirst), pages[0])
	for at, page := range pages[1:] {
		want = append(want, page...)

		if at > 0 {
			want = append(want, OggPacket(OtherSerial, 0, strings.Repeat("\x00", 100*at))...)
		}
	}

	assert.Greater(t, last, 1)
	assert.Equal(t, want, OggVideo(info, video, frames, frames))
}
