// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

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

// errMarker means that the marker of a stream comes before the next frame header.
var errMarker = errors.New("stream marker")

// findHeader moves to the next frame header. When it comes to a page of an Ogg stream first, it goes on inside that
// stream.
//
// Parameters:
//   - ctx: cancels the search between two reads.
//   - until: the offset in the stream before which the header has to start.
//
// Returns:
//   - frame.Header: the header, which the unused bytes start with.
//   - error: [io.EOF] when no header is left, [io.ErrUnexpectedEOF] when the stream ends inside one, a
//     read error, or the context's error. An error for the marker, which the unused bytes then start
//     with.
func (s *source) findHeader(ctx context.Context, until int64) (frame.Header, error) {
	var none frame.Header

	s.input.ctx = ctx //nolint:fatcontext // It takes the place of the one from the search before.

	for ctx.Err() == nil {
		skipped, header, next := s.look(0)

		s.pass(skipped)

		switch {
		case s.offset >= until:
			return none, io.EOF
		case next == landmarkHeader:
			return header, nil
		case next == landmarkMarker:
			return none, errMarker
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

// headerAfter finds the next frame header after some of the unused bytes. It uses none of them.
//
// Parameters:
//   - at: the number of unused bytes to leave out.
//   - until: the offset in the file before which the header has to start.
//
// Returns:
//   - frame.Header: the header.
//   - int: the number of unused bytes before it.
//   - error: [io.EOF] when there is none, an error when it would take too many bytes, or a read error. An error for
//     the marker or the page of a stream that comes first.
func (s *source) headerAfter(at int, until int64) (frame.Header, int, error) {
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
			return none, at, errMarker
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
func (s *source) look(from int) (int, frame.Header, landmark) {
	window := s.buffer.Bytes()[from:]
	next := landmarkNone
	skipped, header, found := frame.Find(window, nil)

	switch {
	case found:
		next = landmarkHeader
	case len(window)-skipped >= syncSize:
		// A single byte does not show that a header was cut. An ID3v1 tag can end with the same one.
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
func (s *source) lookForStart(window []byte) (int, landmark) {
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

// holdsFrame reports whether a frame header starts in some bytes. It can go on after them when they hold at least two
// bytes of it.
//
// Parameters:
//   - data: the bytes.
//
// Returns:
//   - bool: whether one does.
func holdsFrame(data []byte) bool {
	skipped, _, found := frame.Find(data, nil)

	// A single byte does not show that a header was cut. Any page can end with the same one.
	return found || len(data)-skipped >= syncSize
}
