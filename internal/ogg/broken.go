// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import "bytes"

// span holds the start of a FLAC stream and the places of two of its pages.
type span struct {
	// head is the start of the stream in its first page, up to the end of STREAMINFO.
	head Part
	// start is the offset of the first page.
	start int64
	// headStart is the offset of the page that holds the head. It is a later one when the first page comes again.
	headStart int64
	// latest is the offset of the last page that the reader has met after the first one, or 0 when it has met none.
	latest int64
}

// follow notes that a FLAC stream of the link has gone on after its first page.
//
// A damaged page can be one of the stream that counts.
//
// Parameters:
//   - next: a page of the link. The reader has met every page before it. A page after a gap can be in a later link that
//     uses the same number.
func (l *link) follow(next page) {
	later := next.flags&flagFirst == 0

	if later && l.owns(next) || !next.intact && l.takes(next) {
		l.latest = max(l.latest, next.start())
	}

	if other, found := l.others[next.serial]; found && later {
		other.latest = max(other.latest, next.start())

		l.others[next.serial] = other
	}
}

// join notes the first page of another FLAC stream of the link.
//
// That page can come again. The earliest one tells where the stream starts, and the last one before any later page of
// the stream describes it.
//
// Parameters:
//   - next: the page.
func (l *link) join(next page) {
	head := next.part()

	other, known := l.others[next.serial]
	if l.owns(next) || known && (other.latest > 0 || other.head.Offset >= head.Offset) {
		return
	}

	if l.others == nil {
		l.others = map[uint32]span{}
	}

	if !known {
		other.start = next.start()
	}

	// The page only stays valid until the next one. A crafted file can start many streams, so no more of it is kept.
	other.head = Part{Data: bytes.Clone(head.Data[:min(StartSize, len(head.Data))]), Offset: head.Offset}
	other.headStart = next.start()

	l.others[next.serial] = other
}

// replace makes another FLAC stream of the link the one that counts, when a page shows that the first one has broken
// off after its first page.
//
// The first stream has to have more metadata after that page. The metadata of all streams comes before their audio. So
// a page with audio of the other stream shows it, unless a page after the first ones of all streams can be one of the
// first stream. A damaged page shows it too, since a wrong number is unlikely to be that of a stream of the link.
//
// A move can pass over pages of the first stream, so a page after such a gap shows nothing.
//
// More than one other stream can have gone on. The one that has started first then counts, as in a link where none has
// broken off.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether another stream counts now.
func (l *link) replace(next page) bool {
	if !l.partial || l.latest >= l.body || next.start() > l.covered {
		return false
	}

	chosen, found := l.others[next.serial]
	if !found || !next.sounds() {
		return false
	}

	l.serial = next.serial

	for serial, other := range l.others {
		if other.latest > 0 && other.start < chosen.start {
			l.serial, chosen = serial, other
		}
	}

	l.latest, l.sounds, l.partial, l.replaced = chosen.latest, false, false, true

	return true
}
