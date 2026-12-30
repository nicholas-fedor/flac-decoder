// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// landmark is what a search for a frame header comes to in the unused bytes.
type landmark int

// What a search comes to.
const (
	// landmarkNone means that the bytes hold nothing of the kind.
	landmarkNone landmark = iota
	// landmarkCut is the start of a header that the bytes end inside.
	landmarkCut
	// landmarkHeader is a frame header.
	landmarkHeader
	// landmarkMarker is the marker that starts a stream.
	landmarkMarker
	// landmarkPage is a page of an Ogg stream.
	landmarkPage
	// landmarkDamaged is the sync code of a damaged header, right after the last metadata block. Chance bytes seldom
	// read as both.
	landmarkDamaged
	// landmarkPassed is a marker inside other data. The search goes on after it.
	landmarkPassed
)

// ErrMarker means that another stream can start before the next frame header. Its marker or a page comes there.
var ErrMarker = errors.New("stream marker")

// Exhausted reports whether a search that has found nothing has gone over every byte before its limit. Otherwise it has
// come to a marker or to the end of the stream first.
//
// When no unused bytes are left in an Ogg file, the pages gone over count. One of a video can reach past the limit.
//
// Parameters:
//   - until: the offset in the file where the search stops.
//
// Returns:
//   - bool: whether it has.
func (s *Source) Exhausted(until int64) bool {
	if s.pages != nil && s.buffer.Len() == 0 {
		return s.pages.Offset() >= until
	}

	return s.offset >= until
}

// FindHeader moves to the next frame header. When it comes to a page of an Ogg stream first, it goes on inside that
// stream.
//
// Parameters:
//   - ctx: cancels the search between two reads.
//   - until: the offset in the file before which the header has to start, or [NoLimit].
//
// Returns:
//   - frame.Header: the header, which the unused bytes start with.
//   - error: [io.EOF] when no header is left, [io.ErrUnexpectedEOF] when the stream ends inside one, [ErrRead], or the
//     context's error. [ErrMarker] when a marker comes first, which the unused bytes then start with.
func (s *Source) FindHeader(ctx context.Context, until int64) (frame.Header, error) {
	var none frame.Header

	s.input.ctx = ctx //nolint:fatcontext // It takes the place of the one from the search before.

	for ctx.Err() == nil {
		header, next, err := s.advance(until)
		if err != nil {
			return none, err
		}

		switch {
		case s.offset >= until, s.stopped():
			return none, io.EOF
		case next == landmarkHeader:
			return header, nil
		case next == landmarkMarker:
			return none, ErrMarker
		case next == landmarkPassed:
			continue
		case next == landmarkPage:
			s.Unwrap(nil)
		default:
		}

		err = s.fillAfter(next, min(until, s.stop))
		if err != nil {
			return none, err
		}
	}

	return none, fmt.Errorf("find frame: %w", ctx.Err())
}

// HeaderAfter finds the next frame header after some of the unused bytes. It uses none of them.
//
// Parameters:
//   - at: the number of unused bytes to leave out.
//   - until: the offset in the file before which the header has to start, or [NoLimit].
//
// Returns:
//   - frame.Header: the header.
//   - int: the number of unused bytes before it.
//   - error: [io.EOF] when there is none, an error when it would take too many bytes, or [ErrRead]. [ErrMarker] when a
//     marker or a page of an Ogg stream comes first.
func (s *Source) HeaderAfter(at int, until int64) (frame.Header, int, error) {
	var none frame.Header

	for {
		skipped, header, next := s.look(at)

		at += skipped

		offset := s.offset
		if at > 0 {
			offset = s.places.at(s.buffer.Len() - at)
		}

		switch {
		case offset >= until:
			return none, at, io.EOF
		case next == landmarkHeader:
			return header, at, nil
		case next == landmarkMarker || next == landmarkPage:
			return none, at, ErrMarker
		default:
		}

		if s.full() {
			return none, at, errTooLarge
		}

		err := s.fill(s.reach(at, until))
		if err != nil {
			return none, at, err
		}
	}
}

// StopAt makes [Source.FindHeader] find no header from an offset on, or once the work has come to a count. A search
// with a limit of its own does not note the STREAMINFO of another stream, but one that ends here still does.
//
// Parameters:
//   - offset: the offset in the file, or [NoLimit] to go on to the end of the stream again.
//   - work: the count in [Work.Done], or [NoLimit].
func (s *Source) StopAt(offset, work int64) {
	s.stop, s.most = offset, work
}

// advance moves to what comes first in the unused bytes, or to what can still be it with the bytes of the next read. It
// notes the STREAMINFO of another stream that it passes over after a frame, and goes past the metadata of that stream.
//
// A search with a limit only looks for a place in the file, so it notes nothing. It has to use every byte before that
// limit, and none can stay unused as the start of a marker.
//
// Parameters:
//   - until: the offset in the file where the search stops, or [NoLimit].
//
// Returns:
//   - frame.Header: the header, if a frame comes first.
//   - landmark: what comes first.
//   - error: [ErrRead].
func (s *Source) advance(until int64) (frame.Header, landmark, error) {
	skipped, header, next := s.look(0)

	// Metadata that leads nowhere can hold the marker of the next stream.
	for until == NoLimit && s.follows() != NoLimit {
		before, _ := s.places.before(s.follows())
		first := min(int(before), skipped)

		at, found := metadata.FindMarker(s.buffer.Bytes()[first:skipped])

		at += first

		if !found {
			if next == landmarkNone {
				skipped = at
			}

			break
		}

		start := s.stream

		s.Pass(at)

		err := s.passStart()
		if err != nil {
			return header, next, err
		}

		skipped -= int(s.stream - start)
		if skipped >= 0 && next == landmarkHeader {
			continue
		}

		// More bytes can have come with the STREAMINFO. The search goes on where it has stopped.
		from := max(skipped, 0)

		skipped, header, next = s.look(from)

		skipped += from
	}

	s.Pass(skipped)

	if next == landmarkMarker {
		var err error

		next, err = s.judgeMarker()
		if err != nil {
			return header, next, err
		}
	}

	return header, next, nil
}

// fillAfter reads more bytes for a search that has found no header in the unused ones.
//
// Parameters:
//   - next: what the search has come to.
//   - until: the offset in the file where the search stops.
//
// Returns:
//   - error: [io.EOF] when no byte is left, [io.ErrUnexpectedEOF] when a header is cut off there, or [ErrRead].
func (s *Source) fillAfter(next landmark, until int64) error {
	err := s.fill(s.reach(0, until))
	if next == landmarkCut && errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err
}

// look finds what comes first in the unused bytes.
//
// Parameters:
//   - from: the number of bytes to leave out at their start.
//
// Returns:
//   - int: the number of bytes between those and it, or what can still be one with the bytes of the next read.
//   - frame.Header: the header, if it is one.
//   - landmark: what it is.
func (s *Source) look(from int) (int, frame.Header, landmark) {
	window := s.buffer.Bytes()[from:]
	next := landmarkNone
	skipped, header, found := frame.Find(window, nil)

	switch {
	case found:
		next = landmarkHeader
	case showsCut(window[skipped:]):
		next = landmarkCut
	default:
	}

	at, start := s.lookForStart(window[:skipped], from)

	switch {
	case start != landmarkNone:
		return at, header, start
	case !found:
		skipped = at
	default:
	}

	return skipped, header, next
}

// lookForStart finds where a stream starts.
//
// Parameters:
//   - window: the unused bytes before a frame header.
//   - from: the number of unused bytes before those.
//
// Returns:
//   - int: the number of bytes before the start, or before what can still be one with the bytes of the next read.
//   - landmark: a marker, a page or nothing.
func (s *Source) lookForStart(window []byte, from int) (int, landmark) {
	at, next := len(window), landmarkNone

	if first := s.firstMarker(from); first < len(window) {
		marker, found := metadata.FindMarker(window[first:])
		if found {
			next = landmarkMarker
		}

		at = first + marker
	}

	if s.pages != nil {
		return at, next
	}

	page, found := ogg.Find(window)
	if found && page < at {
		return page, landmarkPage
	}

	if next == landmarkNone {
		at = min(at, page)
	}

	return at, next
}

// reach returns the offset before which the next page of an Ogg stream has to start, for a search with a limit.
//
// There is no such offset when the unused bytes have begun a header, since that goes on in the next page.
//
// Parameters:
//   - skipped: the number of unused bytes that have begun nothing.
//   - until: the offset in the file where the search stops.
//
// Returns:
//   - int64: the offset in the file, or [NoLimit] when any page will do.
func (s *Source) reach(skipped int, until int64) int64 {
	if s.buffer.Len() > skipped {
		return NoLimit
	}

	return until
}

// findFrame finds the first frame in some bytes. A header that they end inside only counts when they hold at least two
// bytes of it.
//
// Parameters:
//   - data: the bytes.
//   - ended: whether a header that they end inside can count.
//
// Returns:
//   - int: the offset where a frame can start, or the number of bytes when none can.
//   - bool: whether one does.
func findFrame(data []byte, ended bool) (int, bool) {
	at, _, found := frame.Find(data, nil)

	return at, found || ended && showsCut(data[at:])
}

// showsCut reports whether bytes that end inside a possible frame header show one. A single byte does not. An ID3v1 tag
// or a page of anything can end with the same one.
//
// Parameters:
//   - rest: the bytes from the start of the header, or none.
//
// Returns:
//   - bool: whether they do.
func showsCut(rest []byte) bool {
	return len(rest) >= syncSize
}

// stopped reports whether a search has come to the offset or to the count of the work where it is to stop.
//
// Returns:
//   - bool: whether it has.
func (s *Source) stopped() bool {
	return s.offset >= s.stop || s.Work.Done >= s.most
}
