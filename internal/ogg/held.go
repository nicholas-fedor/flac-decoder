// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"errors"
	"io"
)

// give notes that the reader gives a part.
//
// Parameters:
//   - part: the part.
//
// Returns:
//   - Part: the same one.
func (r *Reader) give(part Part) Part {
	r.given = part.Offset + int64(len(part.Data))

	return part
}

// giveHeld returns the held page, or the start of the stream that has taken its place.
//
// The reader then holds none.
//
// Returns:
//   - Part: the page or the start.
func (r *Reader) giveHeld() Part {
	part := r.held

	r.held = Part{Data: nil, Offset: 0}

	return r.give(part)
}

// giveMetadata returns the held page as a part of the metadata.
//
// Returns:
//   - Part: the page or the start.
//   - error: [io.EOF] when it is the start of another stream after some metadata of the first one. That does not go on
//     there, so the reader still holds the start.
func (r *Reader) giveMetadata() (Part, error) {
	if r.skipped && r.given > r.links.from {
		return Part{Data: nil, Offset: 0}, io.EOF
	}

	return r.giveHeld(), nil
}

// givePage notes that the reader gives the part in a page that it does not hold.
//
// The page can start another stream, whose metadata ends in it or can end there. The reader has gone past none of that.
//
// Parameters:
//   - next: the page, or bytes outside the pages.
//   - part: the part.
//
// Returns:
//   - Part: the same one.
func (r *Reader) givePage(next page, part Part) Part {
	if next.intact && next.heads() {
		r.skipped = false
	}

	return r.give(part)
}

// giveStart returns the held page for a caller that does not know which bytes the reader has left out.
//
// When the start of another stream has taken the place of the page, its STREAMINFO gets the flag for the last metadata
// block, since the audio comes next.
//
// Returns:
//   - Part: the page or the start.
func (r *Reader) giveStart() Part {
	part := r.giveHeld()

	if r.skipped && len(part.Data) == StartSize {
		// The link keeps the bytes as they are in the file.
		part.Data = bytes.Clone(part.Data)

		part.Data[len(marker)] |= lastBlock
	}

	return part
}

// hold keeps the first page of a FLAC stream until the reader has found out whether the stream goes on.
//
// The page takes the place of the one held so far. That one counts as left out when Next would give it.
//
// Parameters:
//   - next: the page.
//   - part: the part of the FLAC stream in it.
func (r *Reader) hold(next page, part Part) {
	if !r.repeats(next) {
		size := int64(len(r.held.Data))

		r.omitted += size

		if r.links.at(r.held.Offset) == r.links.current {
			r.repeated += size
		} else {
			r.repeated = 0
		}
	}

	r.held, r.heldStart = Part{Data: bytes.Clone(part.Data), Offset: part.Offset}, next.start()
	r.apart, r.skipped = false, false
}

// holds reports whether the reader holds a page that starts before an offset.
//
// Parameters:
//   - until: the offset in the file.
//
// Returns:
//   - bool: whether it does.
func (r *Reader) holds(until int64) bool {
	return len(r.held.Data) > 0 && r.heldStart < until
}

// precedes reports whether the held page comes before the next part that Next gives. Every byte counts there, so it
// comes before all others. Only another copy of the page takes its place.
//
// Parameters:
//   - next: the next page, or the bytes before it.
//   - part: the part of the FLAC stream in it.
//
// Returns:
//   - bool: whether it does. It is false when the next page has no part.
func (r *Reader) precedes(next page, part Part) bool {
	return len(part.Data) > 0 && !r.repeats(next)
}

// repeats reports whether a page is another copy of the held one, in the same link and with no bytes outside the pages
// between them. Only the last copy then counts, since the metadata goes on after that one.
//
// Parameters:
//   - next: a page of the FLAC stream, or bytes outside the pages.
//
// Returns:
//   - bool: whether it is.
func (r *Reader) repeats(next page) bool {
	return next.begins() && !r.apart && r.links.at(r.held.Offset) == r.links.current
}

// settled finds out whether what comes next shows which stream goes on, while the reader holds a first page.
//
// When another stream has taken the place of that one, its start takes the place of the page. When the reader has given
// the page already, it holds the start too, unless it has given bytes after that.
//
// Bytes outside the pages show nothing unless they start with a frame. The first page of the next link shows nothing
// either.
//
// Parameters:
//   - next: the next page, or the bytes before it.
//   - part: the part of the FLAC stream in it.
//   - err: the error of looking for it, or nil.
//
// Returns:
//   - bool: whether the page is to be given. It is false when the reader holds none.
func (r *Reader) settled(next page, part Part, err error) bool {
	holds := len(r.held.Data) > 0

	if err != nil {
		return holds && errors.Is(err, io.EOF)
	}

	head, start := r.links.takeOver()
	if len(head.Data) > 0 && head.Offset >= max(r.given, r.held.Offset) {
		r.held, r.heldStart, r.skipped = head, start, true
		r.omitted, r.repeated = r.omitted-r.repeated, 0

		return true
	}

	return holds && (r.stops(next, part) || len(part.Data) > 0 && !next.stray && !next.begins())
}
