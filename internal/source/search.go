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
		skipped, header, next := s.look(0)

		s.Pass(skipped)

		switch {
		case s.offset >= until:
			return none, io.EOF
		case next == landmarkHeader:
			return header, nil
		case next == landmarkMarker:
			return none, ErrMarker
		case next == landmarkPage:
			s.Unwrap(nil)
		default:
		}

		err := s.fill(s.reach(0, until))
		if next == landmarkCut && errors.Is(err, io.EOF) {
			return none, io.ErrUnexpectedEOF
		}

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

	at, start := s.lookForStart(window[:skipped])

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
//
// Returns:
//   - int: the number of bytes before the start, or before what can still be one with the bytes of the next read.
//   - landmark: a marker, a page or nothing.
func (s *Source) lookForStart(window []byte) (int, landmark) {
	at, next := len(window), landmarkNone

	if s.offset >= s.markers && !s.afterMarker {
		marker, found := metadata.FindMarker(window)
		if found {
			next = landmarkMarker
		}

		at = marker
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
