// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"encoding/binary"
	"math"
	"slices"
)

// OggPage holds the raw field values of an Ogg page.
type OggPage struct {
	// Segments holds the sizes of the segments.
	Segments []byte
	// Body holds the bytes of the segments.
	Body []byte
	// Granule is the number of samples up to the end of the last packet that ends on the page.
	Granule uint64
	// Serial is the number of the stream.
	Serial uint32
	// Sequence is the number of the page in the stream.
	Sequence uint32
	// Flags holds the flags.
	Flags byte
}

// OggStream describes how a FLAC stream is put into pages.
type OggStream struct {
	// Segments is the most segments of a page, up to 255.
	Segments int
	// Serial is the number of the stream.
	Serial uint32
}

// Numbers of the streams in an Ogg file.
const (
	// FLACSerial is the number of the FLAC stream.
	FLACSerial = 7
	// OtherSerial is the number of another stream, which most often holds something else.
	OtherSerial = 8
	// LaterSerial is the number of a FLAC stream that starts after the first one.
	LaterSerial = 9
)

// Flags of an Ogg page.
const (
	// OggContinued marks a page that starts inside a packet.
	OggContinued = 1 << iota
	// OggFirst marks the first page of a stream.
	OggFirst
	// OggLast marks the last page of a stream.
	OggLast
)

const (
	// oggSegment is the size of a segment that its packet goes on after, and the most segments of a page.
	oggSegment = 255
	// oggChecksum is the place of the checksum in a page.
	oggChecksum = 22
	// oggSegments is the place of the number of segments, which is the last byte before their sizes.
	oggSegments = 26
	// oggMapping is what comes before the marker of a FLAC stream. The number of metadata blocks is unknown.
	oggMapping = "\x7fFLAC\x01\x00\x00\x00"
	// blockHead is the size of the header of a metadata block.
	blockHead = 4
	// blockSizeBits masks the size of a block in its header.
	blockSizeBits = 1<<24 - 1
)

// OggPacket encodes a page that holds one packet, or the start of one that is larger than a page.
//
// Parameters:
//   - serial: the number of the stream.
//   - flags: the flags of the page.
//   - packet: the packet.
//
// Returns:
//   - []byte: the page.
func OggPacket(serial uint32, flags byte, packet string) []byte {
	page := OggStream{Segments: oggSegment, Serial: serial}.packets([]byte(packet))[0]

	page.Flags = flags

	return page.Bytes()
}

// OggDecoy encodes a page of a stream of something else, which holds a whole frame after its first byte.
//
// Parameters:
//   - flags: the flags of the page.
//
// Returns:
//   - []byte: the page.
func OggDecoy(flags byte) []byte {
	return OggPacket(OtherSerial, flags, "\x00"+string(Noise(1, 2, 16, 16).Frame(3))) //nolint:mnd // Any frame will do.
}

// OggPlaces finds the bytes of a FLAC stream in its pages.
//
// Parameters:
//   - pages: the pages from Pages, which follow each other in a file.
//
// Returns:
//   - []int: the offset in the file of each byte of the stream.
func OggPlaces(pages [][]byte) []int {
	var places []int

	// The first packet holds more before the marker.
	start, before := 0, len(oggMapping)

	for _, page := range pages {
		for at := oggSegments + 1 + int(page[oggSegments]) + before; at < len(page); at++ {
			places = append(places, start+at)
		}

		start, before = start+len(page), 0
	}

	return places
}

// OggVideo encodes an Ogg file with the pages of a video beside FLAC streams. The streams follow each other and have
// the same number. All but the last one are cut off, so they lack their last page with up to four frames.
//
// Parameters:
//   - info: the metadata of every stream, from its marker onward.
//   - video: returns the number of bytes in the page of the video after a page with audio. It takes the index of the
//     stream and that of the page. No page comes there when it returns 0.
//   - streams: the frames of each stream.
//
// Returns:
//   - []byte: the file.
func OggVideo(info []byte, video func(stream, page int) int, streams ...[][]byte) []byte {
	// Each page has up to four frames of two segments.
	const segments = 8

	var file []byte

	for stream, frames := range streams {
		pages := OggStream{Segments: segments, Serial: FLACSerial}.Pages(info, frames...)
		if stream < len(streams)-1 {
			pages = pages[:len(pages)-1]
		}

		file = slices.Concat(file, OggDecoy(OggFirst), pages[0])

		for page, audio := range pages[1:] {
			file = append(file, audio...)

			if size := video(stream, page); size > 0 {
				file = append(file, OggPacket(OtherSerial, 0, string(make([]byte, size)))...)
			}
		}
	}

	return file
}

// Bytes encodes the page with its checksum.
//
// Returns:
//   - []byte: the page.
func (p OggPage) Bytes() []byte {
	out := append([]byte("OggS\x00"), p.Flags)

	out = binary.LittleEndian.AppendUint64(out, p.Granule)
	out = binary.LittleEndian.AppendUint32(out, p.Serial)
	out = binary.LittleEndian.AppendUint32(out, p.Sequence)
	out = append(binary.LittleEndian.AppendUint32(out, 0), byte(len(p.Segments))) //nolint:gosec // At most 255.
	out = slices.Concat(out, p.Segments, p.Body)

	binary.LittleEndian.PutUint32(out[oggChecksum:], CRC32(out))

	return out
}

// Pages puts a FLAC stream into pages. Each metadata block gets a page of its own, unless it needs more.
//
// Parameters:
//   - head: the marker and the metadata blocks.
//   - frames: the frames.
//
// Returns:
//   - [][]byte: the pages.
func (s OggStream) Pages(head []byte, frames ...[]byte) [][]byte {
	var pages []OggPage

	start := len(Marker) + blockSize(head[len(Marker):])
	first := append([]byte(oggMapping), head[:start]...)

	pages = append(pages, s.packets(first)...)

	for head = head[start:]; len(head) > 0; head = head[blockSize(head):] {
		pages = append(pages, s.packets(head[:blockSize(head)])...)
	}

	pages = append(pages, s.packets(frames...)...)

	pages[0].Flags |= OggFirst
	pages[len(pages)-1].Flags |= OggLast

	out := make([][]byte, 0, len(pages))

	for at, page := range pages {
		page.Sequence = uint32(at)

		out = append(out, page.Bytes())
	}

	return out
}

// packets puts packets into pages, as many in each as fit.
//
// Parameters:
//   - packets: the packets.
//
// Returns:
//   - []OggPage: the pages, without the numbers that depend on the pages before them. The number of samples is 0
//     where a packet ends.
func (s OggStream) packets(packets ...[]byte) []OggPage {
	empty := OggPage{Segments: nil, Body: nil, Granule: math.MaxUint64, Serial: s.Serial, Sequence: 0, Flags: 0}
	page := empty

	var pages []OggPage

	for _, packet := range packets {
		for more := true; more; {
			if len(page.Segments) == s.Segments {
				goesOn := page.Segments[s.Segments-1] == oggSegment

				pages, page = append(pages, page), empty

				if goesOn {
					page.Flags = OggContinued
				}
			}

			size := min(len(packet), oggSegment)

			page.Segments = append(page.Segments, byte(size))
			page.Body = append(page.Body, packet[:size]...)
			packet, more = packet[size:], size == oggSegment
		}

		page.Granule = 0
	}

	if len(page.Segments) > 0 {
		pages = append(pages, page)
	}

	return pages
}

// blockSize returns the size of a metadata block by its header.
//
// Parameters:
//   - block: the block.
//
// Returns:
//   - int: the size of its header and its body in bytes.
func blockSize(block []byte) int {
	return blockHead + int(binary.BigEndian.Uint32(block)&blockSizeBits)
}
