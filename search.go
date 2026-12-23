// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// errMarker means that the marker of a stream comes before the next frame header.
var errMarker = errors.New("stream marker")

// findHeader moves to the next frame header.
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
		skipped, header, found := frame.Find(s.buffer.Bytes(), nil)

		// A single byte does not show that a header was cut. An ID3v1 tag can end with the same one.
		cut := s.buffer.Len()-skipped >= syncSize

		if s.markers {
			at, marked := metadata.FindMarker(s.buffer.Bytes()[:skipped])
			if marked {
				s.pass(at)

				return none, errMarker
			}

			if !found {
				// The marker can go on in the bytes of the next read.
				skipped = at
			}
		}

		s.pass(skipped)

		if s.offset >= until {
			return none, io.EOF
		}

		if found {
			return header, nil
		}

		err := s.fill()
		if cut && errors.Is(err, io.EOF) {
			return none, io.ErrUnexpectedEOF
		}

		if err != nil {
			return none, err
		}
	}

	return none, fmt.Errorf("find frame: %w", ctx.Err())
}
