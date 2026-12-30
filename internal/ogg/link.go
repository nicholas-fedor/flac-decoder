// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

// link is a group of streams that start together. Where one Ogg stream follows another, each is a link. So is each part
// of a stream whose first page comes again.
type link struct {
	// streams holds the number of every stream of the link, and whether the reader has met its first page. It is empty
	// when the start of the link is missing.
	streams map[uint32]bool
	// others holds every FLAC stream of the link but the first one, by its number. It is nil when the link has none.
	others map[uint32]span
	// start is the offset in the file of the first page.
	start int64
	// body is the offset after the first pages of all streams.
	body int64
	// end is the offset after the last intact page. The header of a damaged page after it can be wrong, so it can hold
	// bytes of another stream.
	end int64
	// reach is the offset up to which the file is known to hold no other link. Bytes outside the pages can come last.
	reach int64
	// covered is the offset up to which the reader has met every page of the link. A move can leave a gap after it.
	covered int64
	// closed is the offset after the last page of the FLAC stream, or 0 before the reader has met it intact.
	closed int64
	// latest is the offset of the last page that can be one of the FLAC stream after its first one. Bytes outside the
	// pages can be one too.
	latest int64
	// serial is the number of the FLAC stream, once found.
	serial uint32
	// found reports whether the link has a FLAC stream.
	found bool
	// passed reports whether the reader has come from before the link and gone through the first pages of all streams.
	passed bool
	// proven reports whether an intact page has shown the number of the FLAC stream.
	proven bool
	// sounds reports whether the reader has met a frame in an intact page of the FLAC stream.
	sounds bool
	// replaced reports whether another FLAC stream has just taken the place of the first one, until the reader knows.
	replaced bool
	// partial reports whether the format asks for more metadata after the first page of the FLAC stream. That is not so
	// for a stream that starts with the native marker.
	partial bool
}

// choose finds out whether a page shows the FLAC stream of the link. The first page that does chooses it. The number in
// a damaged page can be wrong, so it only counts until an intact page shows one.
//
// Parameters:
//   - next: the page.
func (l *link) choose(next page) {
	if !l.proven && next.shows() && !l.doubts(next) {
		l.serial, l.found, l.proven = next.serial, true, next.intact
	}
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

// cover notes that the reader has met a page of the link, or bytes outside the pages.
//
// Parameters:
//   - next: the page, or the bytes.
//
// Returns:
//   - bool: whether the reader has met every page of the link before them.
func (l *link) cover(next page) bool {
	l.reach = max(l.reach, next.end)

	if next.start() > l.covered {
		return false
	}

	l.covered = max(l.covered, next.end)

	return true
}

// differs reports whether the link shows that it does not repeat an earlier one. The number of another FLAC stream
// does, once it is proven.
//
// When none of the first pages has shown a FLAC stream, the first page of that stream can be lost. An intact page after
// them then shows that the link has no FLAC stream, unless its number is that of a stream of the earlier link.
//
// Parameters:
//   - earlier: the other link.
//   - next: a page of this one.
//
// Returns:
//   - bool: whether it does.
func (l *link) differs(earlier *link, next page) bool {
	if l.found {
		return l.proven && l.serial != earlier.serial
	}

	if !l.passed || !next.intact || next.flags&flagFirst != 0 {
		return false
	}

	return !earlier.holds(next)
}

// doubts reports whether a page seems to be in a later link. That is only so after a move. The start of the later link
// then lies where the reader has not been.
//
// An intact page of a stream that the link does not hold shows it. When the start of the link is missing, the link
// holds no streams, so such a page shows nothing. The number of the FLAC stream can also be missing, or come from a
// damaged page and be wrong. Only the pages in between can then show which link the page is in.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *link) doubts(next page) bool {
	if !next.intact || l.confirms(next) {
		return false
	}

	return len(l.streams) > 0 || !l.proven
}

// extend notes an intact page of the FLAC stream, which can be the last one of it.
//
// Parameters:
//   - next: the page.
func (l *link) extend(next page) {
	l.proven, l.sounds, l.partial = true, l.sounds || next.sounds(), l.partial || next.maps()

	if next.flags&flagLast != 0 {
		l.closed = next.end
	}
}

// holds reports whether the link is known to have started with the stream of a page. That is the FLAC stream, or one
// whose first page the reader has met.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it is.
func (l *link) holds(next page) bool {
	return l.owns(next) || l.streams[next.serial]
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
	return l.proven && next.intact && !l.holds(next) && next.shows()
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

// past reports whether an offset comes after the last page of the FLAC stream.
//
// Parameters:
//   - offset: the offset in the file.
//
// Returns:
//   - bool: whether it does. It is false before the reader has met that page.
func (l *link) past(offset int64) bool {
	return l.closed > 0 && offset >= l.closed
}

// takes reports whether a page belongs to the FLAC stream of the link.
//
// The header of a damaged page can be wrong. The page is taken unless its number is that of another stream whose first
// page the reader has met.
//
// The first page of the FLAC stream can be missing. While the link has none, an intact page is taken in the same way,
// unless it is the first one of its stream.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *link) takes(next page) bool {
	if l.owns(next) {
		return true
	}

	if next.intact && (l.found || next.flags&flagFirst != 0) {
		return false
	}

	return !l.streams[next.serial]
}
