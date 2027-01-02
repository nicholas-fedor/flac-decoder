// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"errors"
	"io"
)

// Part is a run of bytes of the FLAC stream that lie next to each other in the file.
type Part struct {
	// Data holds the bytes, at least one. They stay valid until the next call of a method of the reader.
	Data []byte
	// Offset is the offset in the file of the first byte.
	Offset int64
}

// Reader reads the FLAC stream inside an Ogg stream.
//
// Bytes outside the pages are given too, and so are those of a damaged page. They can hold whole frames.
type Reader struct {
	// failure is an error from the source that Read has yet to give, or nil.
	failure error
	// rest holds the bytes of the metadata that Read has yet to give.
	rest []byte
	// held is the first page of a FLAC stream until the reader has found out whether the stream goes on. It is empty
	// otherwise.
	held Part
	// links tells which pages belong to the FLAC stream.
	links links
	// pages cuts the Ogg stream into its pages.
	pages pages
	// heldStart is the offset in the file where the held page starts, with its header.
	heldStart int64
	// omitted is the number of bytes that Metadata has left out since the last call of Next. They lie outside the pages
	// or in the first page of a stream that has broken off.
	omitted int64
	// repeated is how many of those bytes are in earlier copies of the held page, in the same link. Next does not give
	// them once another stream has taken the place of that page. It never gives a copy that another one follows with no
	// bytes outside the pages between them, so those are in neither number.
	repeated int64
	// given is the offset after the last byte that the reader has given, or that of the last move.
	given int64
	// skipped reports whether the reader has gone past metadata of the FLAC stream before it knew that this one counts.
	skipped bool
	// loose reports whether the last part was outside the pages.
	loose bool
	// apart reports whether Metadata has left out bytes outside the pages after the held page.
	apart bool
}

// NewReader returns a reader of the FLAC stream inside an Ogg stream.
//
// Parameters:
//   - source: the Ogg stream, after the bytes in head.
//   - head: the bytes read of it before.
//   - offset: the offset in the file of the first of them.
//   - find: finds the first frame among some bytes, and is told whether a header that they end inside counts. It
//     returns the offset where a frame can start, or the number of bytes, and whether one does. It tells where the
//     audio starts when the page there is damaged. It is nil when only the metadata counts, which then goes on after
//     any damage.
//
// Returns:
//   - *Reader: the reader.
func NewReader(source io.Reader, head []byte, offset int64, find func(data []byte, ended bool) (int, bool)) *Reader {
	return &Reader{
		failure: nil, rest: nil, held: Part{Data: nil, Offset: 0}, heldStart: 0,
		links: links{
			current: nil, ending: ending{last: nil, within: nil, barren: 0, bound: 0, drained: false}, met: nil,
			from: offset, tail: 0, doubt: 0, count: 0, opening: false, unclosed: false,
		},
		pages: newPages(source, head, offset, find), loose: false, omitted: 0, repeated: 0, apart: false,
		given: offset, skipped: false,
	}
}

// Confine makes the FLAC stream end where the link around an offset ends, or a later one that repeats it. It does
// nothing when that link has no FLAC stream, as when the bytes there follow the pages of other streams.
//
// Parameters:
//   - offset: the offset in the file of a byte that the reader has given.
func (r *Reader) Confine(offset int64) {
	if around := r.links.at(offset); around != nil && around.found {
		r.links.ending = ending{last: around, within: nil, barren: 0, bound: 0, drained: false}
		r.links.ending.limit(around)
	}
}

// Cut reports whether the pages show that the file ends before the FLAC stream does. The last page of a stream has a
// flag. The last one in the file then lacks it, or the file ends inside that page. Damage after a page can hide the
// flag, so nothing is certain then.
//
// Returns:
//   - bool: whether they do. It is false until the reader has come to the end of the file.
func (r *Reader) Cut() bool {
	return r.pages.ended && r.links.unended()
}

// Joins reports whether two bytes are in the pages of the same link, as far as the reader has met them. When the first
// page of the stream comes again between them, they are not. Nor are they when the second one comes after the last page
// of the stream.
//
// Bytes after the last intact page of a link can belong to another stream, as where a native file follows an Ogg file.
//
// Parameters:
//   - before: the offset in the file of the first one.
//   - after: the offset of the second one, which comes later.
//
// Returns:
//   - bool: whether they are.
func (r *Reader) Joins(before, after int64) bool {
	joined := r.links.at(before)

	// The end of a link can lie past the start of a later one that the reader has met since.
	return joined != nil && !joined.past(after) && after < joined.end && r.links.at(after) == joined
}

// Metadata reads the next part of the metadata of the FLAC stream that the file starts with.
//
// It leaves out bytes outside the pages, since they would shift the blocks after them, and ends before a frame that
// starts among them. When the last part was outside the pages, the metadata has started there and goes on there.
//
// A stream can break off after its first page. The metadata is then that of the next stream, up to the end of its
// STREAMINFO when the reader has gone past the rest.
//
// It can also break off later in its metadata. The metadata then ends before the first page of the next stream.
//
// Returns:
//   - Part: the part.
//   - error: [io.EOF] when the audio or another FLAC stream starts, when the file starts with other streams, or at
//     damage that hides what it starts with. Next then goes on from there. Otherwise an error from the source, after
//     which the next call reads the same part again.
func (r *Reader) Metadata() (Part, error) {
	for {
		next, part, err := r.look()
		if r.settled(next, part, err) {
			return r.giveMetadata()
		}

		if err != nil {
			return part, err
		}

		loose := next.stray && r.loose
		if !loose && r.ends(next, part) {
			return Part{Data: nil, Offset: 0}, io.EOF
		}

		r.pages.used = next.size

		if loose != next.stray {
			r.omitted += int64(len(part.Data))

			r.apart = true

			continue
		}

		if len(part.Data) == 0 {
			continue
		}

		r.loose = loose

		if !next.begins() {
			return r.givePage(next, part), nil
		}

		r.hold(next, part)
	}
}

// MoveTo goes to an offset in the file. The caller then has to move the source to the offset that it returns.
//
// That is as far before the other one as a page can start, since a page tells which stream its bytes belong
// to.
//
// Parameters:
//   - offset: the offset. The next part starts at the first byte of the FLAC stream that is not before it.
//
// Returns:
//   - int64: the offset where the source has to go on.
func (r *Reader) MoveTo(offset int64) int64 {
	start := max(offset-maxPageSize+1, 0)

	r.failure, r.rest, r.held = nil, nil, Part{Data: nil, Offset: 0}
	r.given, r.skipped = offset, false

	r.pages.moveTo(start)
	r.links.move(offset)

	return start
}

// Next reads the next part of the FLAC stream.
//
// When a stream breaks off after its first page, the start of the next one comes in the place of that page. It comes
// after it when the reader has given the page already. It goes up to the end of STREAMINFO, which then has the flag for
// the last block.
//
// When the first page comes several times in a row, only the last copy counts.
//
// Parameters:
//   - until: the offset in the file before which the page of the part has to start.
//
// Returns:
//   - Part: the part.
//   - error: [io.EOF] when the stream has ended or has no such page, or an error from the source, after which the
//     next call reads the same part again.
func (r *Reader) Next(until int64) (Part, error) {
	r.omitted, r.repeated = 0, 0

	start, within := r.Offset(), r.links.current

	// What counts is where the next page starts. After a move, that can be before the target, unlike the offset above.
	for r.pages.offset+int64(r.pages.used) < until {
		next, part, err := r.look()

		if r.settled(next, part, err) || r.holds(until) && r.precedes(next, part) {
			return r.giveStart(), nil
		}

		if errors.Is(err, io.EOF) {
			r.links.ending.remember(start, within, next)
		}

		if err != nil {
			return part, err
		}

		r.pages.used = next.size

		if len(part.Data) == 0 {
			continue
		}

		r.loose = next.stray

		if !next.begins() {
			return r.givePage(next, part), nil
		}

		r.hold(next, part)
	}

	// An error can have left a page that a later limit comes before. It then waits for a call with a higher one.
	if r.holds(until) {
		return r.giveStart(), nil
	}

	return Part{Data: nil, Offset: 0}, io.EOF
}

// Offset returns how far the reader has come in the file.
//
// Returns:
//   - int64: the offset after the last byte that it has gone over. After a move, it is at least the target, although
//     the source starts before that.
func (r *Reader) Offset() int64 {
	return max(r.pages.offset+int64(r.pages.used), r.links.from)
}

// Omitted returns how many bytes Metadata has left out since the last call of Next, which gives them.
//
// They lie outside the pages or in the first page of a stream that has broken off.
//
// Returns:
//   - int64: the number of bytes.
func (r *Reader) Omitted() int64 {
	return r.omitted
}

// Read reads bytes of the metadata, as Metadata does.
//
// When the source fails before it shows whether a stream goes on after its first page, Read gives that page before the
// error.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the number of bytes.
//   - error: [io.EOF] after the metadata, or an error from the source.
func (r *Reader) Read(dst []byte) (int, error) {
	if len(r.rest) == 0 {
		err := r.failure
		if err != nil {
			r.failure = nil

			return 0, err
		}

		part, err := r.Metadata()
		if err != nil && len(r.held.Data) > 0 {
			part, r.failure, err = r.giveHeld(), err, nil
		}

		if err != nil {
			return 0, err
		}

		r.rest = part.Data
	}

	count := copy(dst, r.rest)

	r.rest = r.rest[count:]

	return count, nil
}

// Release undoes Confine, so that the reader goes on into the next FLAC stream.
func (r *Reader) Release() {
	r.links.ending = ending{last: nil, within: nil, barren: 0, bound: 0, drained: false}
}

// Skipped reports whether the metadata lacks the blocks after STREAMINFO, since the reader has gone past them before it
// knew that their stream counts. Nothing is damaged then, and the audio comes next.
//
// Returns:
//   - bool: whether it does.
func (r *Reader) Skipped() bool {
	return r.skipped
}

// ends reports whether the metadata ends before a page, or before bytes outside the pages.
//
// It ends where the audio can start. It also ends at a page that starts the FLAC stream after the reader has given some
// of the metadata, which starts again there. The page is that of another stream, or that of the same one that has come
// again. While the reader holds a page, that one comes first.
//
// Parameters:
//   - next: the page, or the bytes.
//   - part: the part of the FLAC stream in it.
//
// Returns:
//   - bool: whether it does.
func (r *Reader) ends(next page, part Part) bool {
	again := len(part.Data) > 0 && next.intact && next.heads()

	return r.stops(next, part) || again && len(r.held.Data) == 0 && r.given > r.links.from
}

// look returns the next page and the part of the FLAC stream in it. The page stays the next one until its bytes are
// used.
//
// Returns:
//   - page: the page, or the bytes before the next one.
//   - Part: the part, from the offset of the last move onward. It has no bytes when the page is of another stream.
//   - error: [io.EOF] when neither this page nor a later one belongs to the stream, or an error from the source.
func (r *Reader) look() (page, Part, error) {
	var none Part

	if r.links.ending.empty(r.Offset(), r.links.current) {
		var end page

		r.pages.ended = r.links.ending.drained

		return end, none, io.EOF
	}

	next, err := r.pages.next()

	if err != nil || next.end <= r.links.from {
		return next, none, err
	}

	ours, err := r.links.meet(next)
	if err != nil || !ours {
		return next, none, err
	}

	part := next.part()
	passed := min(max(r.links.from-part.Offset, 0), int64(len(part.Data)))

	return next, Part{Data: part.Data[passed:], Offset: part.Offset + passed}, nil
}

// stops reports whether the metadata ends before a page, or before bytes outside the pages.
//
// Parameters:
//   - next: the page, or the bytes.
//   - part: the part of the FLAC stream in it.
//
// Returns:
//   - bool: whether it does. That is where the audio starts, or where the file has shown that it starts with other
//     streams.
func (r *Reader) stops(next page, part Part) bool {
	return r.links.lacks(next) || len(part.Data) > 0 && next.starts()
}
