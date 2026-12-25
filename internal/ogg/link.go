// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

// link is a group of streams that start together. Where one Ogg stream follows another, each is a link.
type link struct {
	// streams holds the number of every stream of the link, and whether the reader has met its first page. It is empty
	// when the start of the link is missing.
	streams map[uint32]bool
	// start is the offset in the file of the first page.
	start int64
	// body is the offset after the first pages of all streams.
	body int64
	// end is the offset after the last intact page. The header of a damaged page after it can be wrong, so it can hold
	// bytes of another stream.
	end int64
	// reach is the offset up to which the file is known to hold no other link. Bytes outside the pages can come last.
	reach int64
	// closed is the offset after the last page of the FLAC stream, or 0 before the reader has met it intact.
	closed int64
	// serial is the number of the FLAC stream, once found.
	serial uint32
	// found reports whether the link has a FLAC stream.
	found bool
	// proven reports whether an intact page has shown the number of the FLAC stream.
	proven bool
}

// confirms reports whether a page is sure to be in the link.
//
// A page that starts no later than the link is known to reach is. So is every page that the reader meets in turn. After
// a move, a page of one of the streams is too. The number in a damaged page can be wrong, so it only counts when it is
// that of the FLAC stream.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it is.
func (l *link) confirms(next page) bool {
	_, known := l.streams[next.serial]

	return next.start() <= l.reach || next.intact && known || l.owns(next)
}

// extend notes a page of the FLAC stream, which can be the last one of it. Only an intact page shows either.
//
// Parameters:
//   - next: the page.
func (l *link) extend(next page) {
	if !next.intact {
		return
	}

	l.proven = true

	if next.flags&flagLast != 0 {
		l.closed = next.end
	}
}

// over reports whether a page belongs to the FLAC stream of a later link whose first page is damaged or missing. The
// page then holds a FLAC stream that did not start with this link, which has another one.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *link) over(next page) bool {
	return l.proven && next.intact && !l.owns(next) && !l.streams[next.serial] && next.shows()
}

// owns reports whether a page has the number of the FLAC stream.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *link) owns(next page) bool {
	return l.found && next.serial == l.serial
}

// past reports whether a page, or bytes outside the pages, come after the last page of the FLAC stream.
//
// Parameters:
//   - next: the page, or the bytes.
//
// Returns:
//   - bool: whether they do.
func (l *link) past(next page) bool {
	return l.closed > 0 && next.start() >= l.closed
}
