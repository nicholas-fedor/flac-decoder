// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

// ending tells where the FLAC stream ends. That is in the link that the reader has been confined to, or in a later one
// that repeats it.
type ending struct {
	// last is the link that the stream ends with, unless later links repeat it. The stream then ends with those. It is
	// nil when the reader goes on into the next FLAC stream.
	last *link
	// bound is the offset where the stream has ended, or 0 before the reader has found it. No link that starts there or
	// after it counts.
	bound int64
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
