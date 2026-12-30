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
	// met holds the links that the reader has met, in the order of the file.
	met []*link
	// ending tells where the FLAC stream ends.
	ending ending
	// from is the offset of the last move, or where the reader started. Bytes before it are left out.
	from int64
	// tail is the offset after the last bytes of a FLAC stream that the reader has met.
	tail int64
	// doubt is the offset of a damaged page with another number that can be the last one of the FLAC stream. One
	// before the tail does not count.
	doubt int64
	// count is the number of streams that the links hold.
	count int
	// opening reports whether every page since the start of the current link was the first one of a stream, with no
	// frame outside the pages.
	opening bool
	// unclosed reports whether those bytes are a page that the end of the file cuts, or an intact one without the flag
	// for the last page.
	unclosed bool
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

// beside reports whether a page is the first one of another FLAC stream that starts together with the one that counts.
//
// A damaged page with another number can belong to that one. While the streams start, a page that holds the start of a
// stream does not, since that one has its own already.
//
// Parameters:
//   - next: the page.
//
// Returns:
//   - bool: whether it is.
func (l *links) beside(next page) bool {
	around := l.current

	return l.opening && around.proven && next.maps() && !around.owns(next) && !around.past(next.start())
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

		if l.current.replace(next) {
			l.forget()
		}

		l.settle()

		return
	}

	// The flag of a damaged page can be wrong.
	if !next.intact {
		return
	}

	// A FLAC stream without audio can end with its first page. Only another FLAC stream then starts a link, since a
	// video of the same link can start after that page.
	if !l.opening && start > l.current.body || next.shows() && l.current.past(start) {
		l.open(start)
	}

	l.current.body = max(l.current.body, next.end)
}

// forget drops what the reader knows of the end of the FLAC stream of the current link.
//
// It is for when another stream has taken its place.
func (l *links) forget() {
	l.ending.forget(l.current)

	l.current.closed = 0

	// The last known bytes of a FLAC stream can also be in a later link.
	if l.at(l.tail-1) == l.current {
		l.tail, l.unclosed = 0, false
	}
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
	if l.ending.past(l.current, next) {
		return false, io.EOF
	}

	if next.stray {
		l.pass(next)
		l.trail(next)

		return true, nil
	}

	l.enter(next)
	l.current.choose(next)

	if l.ending.reached(l.current, next) {
		return false, io.EOF
	}

	taken := l.current.takes(next) && !l.beside(next)

	l.place(next)

	if l.current.owns(next) {
		l.trail(next)
	} else if !next.intact && l.current.confirms(next) {
		l.suspect(next)
	}

	l.ending.limit(l.current)

	return taken, nil
}

// move goes to an offset.
//
// Parameters:
//   - offset: the offset in the file.
func (l *links) move(offset int64) {
	l.current, l.from, l.opening = l.at(offset), offset, false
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
			streams: map[uint32]bool{}, others: nil, start: start, body: start, end: start,
			reach: start, covered: start, closed: 0, latest: 0, serial: 0, found: false, passed: false,
			proven: false, sounds: false, replaced: false, partial: false,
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
	if l.current != nil && next.start() <= l.current.reach && l.current.cover(next) {
		l.current.latest = max(l.current.latest, next.start())
	}

	if next.starts() {
		l.settle()
	}
}

// place notes how far the current link reaches, once a page is known to be in it. It also notes where the FLAC stream
// of the link ends.
//
// Parameters:
//   - next: the page.
func (l *links) place(next page) {
	current := l.current

	if !current.confirms(next) {
		return
	}

	if current.cover(next) {
		current.follow(next)
	}

	// The header of a damaged page can be wrong. Another page then shows whether the link goes on after it.
	if !next.intact {
		return
	}

	current.end = max(current.end, next.end)

	if current.owns(next) {
		current.extend(next)
	}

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

	if next.flags&flagFirst != 0 && next.shows() {
		l.current.join(next)
	}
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

// settle notes that all streams of the current link have started. The reader has only met the first page of each one
// when it has come from before the link. A move into the link can pass over some of them.
func (l *links) settle() {
	if l.opening && l.current.start > l.from {
		l.current.passed = true
	}

	l.opening = false
}

// suspect notes a damaged page with another number, which can be the last one of the FLAC stream. The number of such a
// page can be wrong. The first one after the last known page of the stream counts.
//
// A page that the end of the file cuts is not the last one.
//
// Parameters:
//   - next: the page.
func (l *links) suspect(next page) {
	start := next.start()
	if next.cut || !l.current.found || start < l.tail {
		return
	}

	if !l.suspects() || start < l.doubt {
		l.doubt = start
	}
}

// suspects reports whether a damaged page after the last known one of the FLAC stream can be the last one of it.
//
// A page in a later link without a FLAC stream cannot, since the stream has to end before that link. A move can pass
// over the start of that link, so the links that the reader has met by now decide.
//
// Returns:
//   - bool: whether one can.
func (l *links) suspects() bool {
	if l.doubt < l.tail {
		return false
	}

	around := l.at(l.doubt)

	return around != nil && around.found
}

// takeOver returns the start of the FLAC stream of the current link, once after it has taken the place of another one.
//
// Returns:
//   - Part: the start, up to the end of STREAMINFO. It is empty when none has.
//   - int64: the offset in the file where the page with that start begins.
func (l *links) takeOver() (Part, int64) {
	if l.current == nil || !l.current.replaced {
		return Part{Data: nil, Offset: 0}, 0
	}

	l.current.replaced = false

	other := l.current.others[l.current.serial]

	return other.head, other.headStart
}

// trail notes whether a page of the FLAC stream is whole and has the flag for the last page, when no later bytes are
// known to belong to one.
//
// Encoders put no flag on the last page of a stream without audio, so only a stream with a frame lacks it. The flags of
// a damaged page can be wrong, so it does not lack it either.
//
// Bytes outside the pages can be a damaged page that had the flag. Those that the end of the file cuts cannot, so they
// change nothing.
//
// Parameters:
//   - next: a page with the number of the FLAC stream, or bytes outside the pages.
func (l *links) trail(next page) {
	if next.end < l.tail || next.cut && next.stray {
		return
	}

	lacks := next.intact && next.flags&flagLast == 0 && l.current.sounds

	l.tail, l.unclosed = next.end, next.cut || lacks
}

// unended reports whether the FLAC stream lacks its last page, with no later page that can be it.
//
// Returns:
//   - bool: whether it does.
func (l *links) unended() bool {
	return l.unclosed && !l.suspects()
}
