// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"cmp"
	"io"
	"slices"
)

// links tells which pages belong to a FLAC stream.
type links struct {
	// current is the link that the reader is in, or nil when the next page starts one.
	current *link
	// last is the link that the FLAC stream ends with, or nil when it goes on in the next one.
	last *link
	// met holds the links that the reader has met, in the order of the file.
	met []*link
	// count is the number of streams that the links hold.
	count int
	// opening reports whether every page since the start of the current link was the first one of a stream, with no
	// frame outside the pages.
	opening bool
}

// maxMet is the most links that a reader remembers, and the most streams in all of them. A real file has a few.
// Without a limit, a crafted stream could take up more memory with every page.
const maxMet = 1 << 16

// at returns the last link that starts at an offset or before it.
//
// Parameters:
//   - offset: the offset in the file.
//
// Returns:
//   - *link: the link, or nil when the reader has met none there.
func (l *links) at(offset int64) *link {
	after, _ := l.search(offset + 1)
	if after == 0 {
		return nil
	}

	return l.met[after-1]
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
func (l *links) doubts(next page) bool {
	current := l.current

	if !next.intact || current.confirms(next) {
		return false
	}

	return len(current.streams) > 0 || !current.proven
}

// ended reports whether a page shows that the FLAC stream has ended, which can only be when it has a last link. A later
// link shows it, and so does a page that seems to be in one.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *links) ended(next page) bool {
	return l.last != nil && (l.current.start > l.last.start || l.doubts(next))
}

// enter finds out whether a page starts a link.
//
// All streams of a link start before any of them goes on, so their first pages follow each other. A first page that
// comes later starts another link. When that page is damaged or missing, the first intact page with audio starts it.
//
// Parameters:
//   - next: the page.
func (l *links) enter(next page) {
	start := next.start()

	if l.current == nil {
		l.open(start)
	}

	if next.flags&flagFirst == 0 {
		if l.current.over(next) {
			l.open(start)
		}

		l.opening = false

		return
	}

	// The flag of a damaged page can be wrong.
	if !next.intact {
		return
	}

	if !l.opening && start > l.current.body {
		l.open(start)
	}

	l.current.body = max(l.current.body, next.end)
}

// lacks reports whether the link has no FLAC stream although a page shows that all of its streams have started. A
// damaged page counts as one that shows it, since it can hide the start of the FLAC stream.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it has none.
func (l *links) lacks(next page) bool {
	return l.current == nil || !l.current.found && (!next.intact || !l.opening)
}

// meet notes the next page, or the bytes before it, and finds out whether they belong to the FLAC stream. Bytes outside
// the pages always do before its end.
//
// Parameters:
//   - next: the page, or the bytes.
//
// Returns:
//   - bool: whether they do.
//   - error: [io.EOF] when the stream has ended before them.
func (l *links) meet(next page) (bool, error) {
	if l.last != nil && l.last.past(next) {
		return false, io.EOF
	}

	if next.stray {
		l.pass(next)

		return true, nil
	}

	l.enter(next)

	if l.ended(next) {
		return false, io.EOF
	}

	taken := l.takes(next)

	l.place(next)

	return taken, nil
}

// move goes to an offset.
//
// Parameters:
//   - offset: the offset in the file.
func (l *links) move(offset int64) {
	l.current, l.opening = l.at(offset), false
}

// open goes to the link that starts at an offset.
//
// Parameters:
//   - start: the offset in the file.
func (l *links) open(start int64) {
	at, known := l.search(start)

	if known {
		l.current = l.met[at]
	} else {
		l.current = &link{
			streams: map[uint32]bool{}, start: start, body: start, end: start, reach: start, closed: 0, serial: 0,
			found: false, proven: false,
		}

		if len(l.met) < maxMet {
			l.met = slices.Insert(l.met, at, l.current)
		}
	}

	l.opening = true
}

// pass notes bytes outside the pages. The current link goes on after them when it is known to reach them. A frame among
// them shows that all of its streams have started.
//
// Parameters:
//   - next: the bytes.
func (l *links) pass(next page) {
	if l.current != nil && next.start() <= l.current.reach {
		l.current.reach = max(l.current.reach, next.end)
	}

	l.opening = l.opening && !next.starts()
}

// place notes how far the current link reaches, once a page is known to be in it.
//
// Parameters:
//   - next: the page.
func (l *links) place(next page) {
	current := l.current

	if !current.confirms(next) {
		return
	}

	current.reach = max(current.reach, next.end)

	// The header of a damaged page can be wrong. Another page then shows whether the link goes on after it.
	if !next.intact {
		return
	}

	current.end = max(current.end, next.end)

	// A stream whose first page is damaged shows later. When the start of the link is missing, the streams that the
	// reader has met are not all of them, so it notes none.
	if next.flags&flagFirst != 0 || len(current.streams) > 0 {
		l.remember(next)
	}
}

// remember notes the stream of a page as one of the current link.
//
// Parameters:
//   - next: the page.
func (l *links) remember(next page) {
	started, known := l.current.streams[next.serial]
	if !known {
		if l.count == maxMet {
			return
		}

		l.count++
	}

	l.current.streams[next.serial] = started || next.flags&flagFirst != 0
}

// search finds the links that start before an offset.
//
// Parameters:
//   - start: the offset in the file.
//
// Returns:
//   - int: the number of links that the reader has met and that start before it.
//   - bool: whether the next one starts there.
func (l *links) search(start int64) (int, bool) {
	return slices.BinarySearchFunc(l.met, start, func(met *link, start int64) int {
		return cmp.Compare(met.start, start)
	})
}

// takes reports whether a page belongs to the FLAC stream of the link. The first page that shows a FLAC stream
// chooses it.
//
// The header of a damaged page can be wrong. The page is taken unless its number is that of another stream whose first
// page the reader has met. The number that it gives for the FLAC stream only counts until an intact page shows one.
//
// The first page of the FLAC stream can be missing. While the link has none, an intact page is taken in the same way.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it does.
func (l *links) takes(next page) bool {
	current := l.current

	if !current.proven && next.shows() && !l.doubts(next) {
		current.serial, current.found, current.proven = next.serial, true, next.intact
	}

	if current.owns(next) {
		current.extend(next)

		return true
	}

	if next.intact && (current.found || next.flags&flagFirst != 0) {
		return false
	}

	return !current.streams[next.serial]
}
