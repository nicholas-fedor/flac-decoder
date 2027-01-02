// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import "bytes"

// page is a page of an Ogg stream, or a run of bytes that belong to no page.
type page struct {
	// segments holds the sizes of the segments of the body.
	segments []byte
	// body holds the bytes after the header. A page that is cut short holds fewer than its header says.
	body []byte
	// end is the offset in the file after the last byte of the body.
	end int64
	// size is the size in bytes of the header and the body.
	size int
	// serial is the number of the stream that the page belongs to.
	serial uint32
	// flags holds the flags of the header.
	flags byte
	// intact reports whether the checksum matches. The header of any other page can be wrong.
	intact bool
	// stray reports whether the bytes belong to no page.
	stray bool
	// framed reports whether bytes that belong to no page start with a frame, as far as they show.
	framed bool
	// cut reports whether the file ends inside the page, by the sizes in its header. For bytes that belong to no page,
	// it reports whether they are the start of a page header that the file ends inside.
	cut bool
}

// What a page starts with.
const (
	// Capture is the text that every page starts with.
	Capture = "OggS"
	// version is the version of the format, which comes next.
	version = "\x00"
)

// Places of the fields in a page header. Numbers have their lowest byte first.
const (
	// flagsAt is the place of the flags.
	flagsAt = 5
	// serialAt is the place of the serial number, which has 32 bits.
	serialAt = 14
	// checksumAt is the place of the checksum, which has 32 bits.
	checksumAt = 22
	// segmentsAt is the place of the number of segments. A byte with the size of each one follows.
	segmentsAt = 26
	// headerSize is the size in bytes of the header without the sizes of the segments.
	headerSize = 27
)

// maxSegments is the most segments that a page can have, and the most bytes in each.
const maxSegments = 255

// maxPageSize is the size in bytes of the largest page.
const maxPageSize = headerSize + maxSegments + maxSegments*maxSegments

// Flags of a page header.
const (
	// flagContinued marks a page that starts inside a packet.
	flagContinued = 1 << iota
	// flagFirst marks the first page of a stream.
	flagFirst
	// flagLast marks the last page of a stream.
	flagLast
)

// What a FLAC stream starts with.
const (
	// marker starts a native stream. The first streams in Ogg held it with nothing before it.
	marker = "fLaC"
	// mapping starts the first packet of a stream, with 1 as the main number of its version.
	mapping = "\x7fFLAC\x01"
	// mappingSize is the size in bytes of what comes before the marker in that packet. The rest of it are the
	// second number of the version and the number of metadata blocks.
	mappingSize = 9
	// StartSize is the size in bytes of the marker and of STREAMINFO, which comes first after it.
	StartSize = 42
	// lastBlock is the flag of the last metadata block, in the first byte of its header.
	lastBlock = 0x80
)

// The sync code that starts a frame.
const (
	// syncFirst is its first byte.
	syncFirst = 0xff
	// syncSecond is the second byte, whose last bit is not part of it.
	syncSecond = 0xf8
	// syncMask masks that bit.
	syncMask = 0xfe
	// syncSize is the size of both bytes.
	syncSize = 2
)

// Find finds the start of a page in window.
//
// Parameters:
//   - window: the bytes to search.
//
// Returns:
//   - int: the offset of the page, or else the offset where a search of a longer window starts again.
//   - bool: whether one was found.
func Find(window []byte) (int, bool) {
	const start = Capture + version

	at := bytes.Index(window, []byte(start))
	if at >= 0 {
		return at, true
	}

	// The window can end inside the start of a page.
	size := min(len(start)-1, len(window))
	for !bytes.HasSuffix(window, []byte(start[:size])) {
		size--
	}

	return len(window) - size, false
}

// audio returns the part of the body that belongs to the FLAC stream.
//
// Returns:
//   - []byte: the body, without what a first page has before the marker.
func (p page) audio() []byte {
	if p.maps() {
		return p.body[mappingSize:]
	}

	return p.body
}

// begins reports whether an intact page starts a FLAC stream whose metadata goes on in later pages.
//
// The metadata of a stream that starts with the native marker can end there. It does end there when the first block has
// the flag for the last one. No reader of the metadata goes on after such a page.
//
// Returns:
//   - bool: whether it does.
func (p page) begins() bool {
	const block = mappingSize + len(marker)

	return p.intact && p.maps() && len(p.body) > block && p.body[block]&lastBlock == 0
}

// heads reports whether the page starts a FLAC stream, in the mapping of RFC 9639 or with the native marker.
//
// Returns:
//   - bool: whether it does.
func (p page) heads() bool {
	return p.maps() || p.flags&flagContinued == 0 && bytes.HasPrefix(p.body, []byte(marker))
}

// maps reports whether the page starts a FLAC stream.
//
// Returns:
//   - bool: whether it does.
func (p page) maps() bool {
	return p.flags&flagContinued == 0 && len(p.body) >= mappingSize && bytes.HasPrefix(p.body, []byte(mapping))
}

// part returns the part of the FLAC stream in the page.
//
// Returns:
//   - Part: the part, which has no bytes when the body has none for the stream.
func (p page) part() Part {
	data := p.audio()

	return Part{Data: data, Offset: p.end - int64(len(data))}
}

// shows reports whether the page belongs to a FLAC stream, as far as its packets show. The first page of a FLAC
// stream shows it. So does a page with a packet that starts as a frame.
//
// Returns:
//   - bool: whether it shows one.
func (p page) shows() bool {
	return p.heads() || p.sounds()
}

// sounds reports whether a packet of the page starts as a frame.
//
// Returns:
//   - bool: whether one does. It is false for a page that only holds a later part of a frame.
func (p page) sounds() bool {
	if p.starts() {
		return true
	}

	rest := p.body

	for _, segment := range p.segments {
		rest = rest[min(int(segment), len(rest)):]

		// A packet ends with a segment that is not full, and the next one starts after it.
		if segment < maxSegments && startsFrame(rest) {
			return true
		}
	}

	return false
}

// start returns where the page starts.
//
// Returns:
//   - int64: the offset in the file of its first byte.
func (p page) start() int64 {
	return p.end - int64(p.size)
}

// starts reports whether the page, or the bytes that belong to no page, start with a frame, as far as they show.
//
// Returns:
//   - bool: whether it does.
func (p page) starts() bool {
	return p.framed || p.flags&flagContinued == 0 && startsFrame(p.body)
}

// startsFrame reports whether a packet is a frame, as far as its first bytes show. No metadata block starts with the
// same ones.
//
// Parameters:
//   - packet: the packet.
//
// Returns:
//   - bool: whether it is.
func startsFrame(packet []byte) bool {
	return len(packet) >= syncSize && packet[0] == syncFirst && packet[1]&syncMask == syncSecond
}
