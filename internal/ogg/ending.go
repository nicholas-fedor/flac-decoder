// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

// ending tells where the FLAC stream ends. That is in the link that the reader has been confined to, or in a later one
// that repeats it.
type ending struct {
	// last is the link that the stream ends with, unless later links repeat it. The stream then ends with those. It is
	// nil when the reader goes on into the next FLAC stream.
	last *link
	// within is the link in which a reader finds no more of the FLAC stream from an offset on, or nil when
	// none is known. In another link, pages with the same numbers can belong to other streams.
	within *link
	// barren is that offset. The pages of a video can go on for long after it, and a search can come there again and
	// again.
	barren int64
	// bound is the offset where the stream has ended, or 0 before the reader has found it. No link that starts there or
	// after it counts.
	bound int64
	// drained reports whether the search that has shown the barren offset came to the end of the file.
	drained bool
}

// covers reports whether the last page of the FLAC stream can be in a link. The stream goes on after any link before
// the last one.
//
// Parameters:
//   - current: the link that the reader is in, or nil.
//
// Returns:
//   - bool: whether it can. It is false when the stream has no last link.
func (e *ending) covers(current *link) bool {
	return e.last != nil && current != nil && current.start >= e.last.start
}

// empty reports whether a reader is known to find no more of the FLAC stream from an offset on.
//
// Parameters:
//   - offset: the offset.
//   - current: the link that the reader is in, or nil.
//
// Returns:
//   - bool: whether it is.
func (e *ending) empty(offset int64, current *link) bool {
	return e.within != nil && e.within == current && offset >= e.barren
}

// forget drops what is known from the FLAC stream of a link, once another stream has taken its place.
//
// Whether a later link repeats the last one depends on the stream of the last one. When that changes, nothing that is
// known of the end counts.
//
// Parameters:
//   - current: the link, which still knows the last page of the first stream.
func (e *ending) forget(current *link) {
	if current == e.last || e.bound == current.closed {
		e.bound = 0
	}

	if current == e.last || current == e.within {
		e.within = nil
	}
}

// limit notes where the FLAC stream has ended, once the reader has met its last page.
//
// Parameters:
//   - current: a link that the reader has met.
func (e *ending) limit(current *link) {
	if closed := current.closed; e.covers(current) && closed > 0 && (e.bound == 0 || closed < e.bound) {
		e.bound = closed
	}
}

// past reports whether a page, or bytes outside the pages, come after the last page of the FLAC stream. After a move,
// they can also be in a link that starts where the stream has already ended.
//
// Parameters:
//   - current: the link that the reader is in, or nil.
//   - next: the page, or the bytes.
//
// Returns:
//   - bool: whether they do.
func (e *ending) past(current *link, next page) bool {
	return e.covers(current) && (current.past(next.start()) || e.bound > 0 && current.start >= e.bound)
}

// reached finds out whether a page shows that the FLAC stream has ended. Without a last link, none does.
//
// A later link that differs from the last one shows it, and the stream then ends where that link starts. A page that
// seems to be in a link that the reader has not met shows it too.
//
// Parameters:
//   - current: the link that the page is in.
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (e *ending) reached(current *link, next page) bool {
	if e.last == nil {
		return false
	}

	if current.start > e.last.start && current.differs(e.last, next) {
		e.bound = current.start

		return true
	}

	return current.doubts(next)
}

// remember notes that a search has come to the end of the FLAC stream without finding any more of it.
//
// It does nothing when the reader can still find out more, so that a later search could get further:
//   - The stream has no last link.
//   - No intact page has shown the FLAC stream of the link.
//   - The page only seems to come after the end.
//   - The search has started after the end. A move into the first pages of a link can make that seem to come too early.
//
// Parameters:
//   - start: the offset where the search has started.
//   - within: the link that the reader was in there, or nil.
//   - next: the page that ended the search. It is empty when no bytes of the file are left, or none that count.
func (e *ending) remember(start int64, within *link, next page) {
	certain := next.size == 0 || start < e.bound && next.start() >= e.bound

	if e.last != nil && within != nil && within.proven && certain && !e.empty(start, within) {
		e.barren, e.within, e.drained = start, within, next.size == 0
	}
}
