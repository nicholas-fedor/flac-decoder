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

	s.input = input{reader: s.input.reader, ctx: ctx}

	for ctx.Err() == nil {
		skipped, header, next := s.look()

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

		err := s.fill(until)
		if next == landmarkCut && errors.Is(err, io.EOF) {
			return none, io.ErrUnexpectedEOF
		}

		if err != nil {
			return none, err
		}
	}

	return none, fmt.Errorf("find frame: %w", ctx.Err())
}

// look finds what comes first in the unused bytes.
//
// Returns:
//   - int: the number of bytes before it, or before what can still be one with the bytes of the next read.
//   - frame.Header: the header, if it is one.
//   - landmark: what it is.
func (s *source) look() (int, frame.Header, landmark) {
	window := s.buffer.Bytes()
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

	if s.offset >= s.markers && !s.afterCopy {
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
