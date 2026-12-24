// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
)

// Unwrap goes on with the FLAC stream inside an Ogg stream, from the first page among the unused bytes.
// [metadata.Read] calls it when it comes to a page.
//
// Parameters:
//   - head: the bytes read last, which start the page.
func (s *source) Unwrap(head []byte) {
	// A tag with a wrong size can lead over the first pages to a later one.
	first, _ := ogg.Find(s.buffer.Bytes())

	s.pass(min(first, s.ahead-len(head)))

	s.pages = ogg.NewReader(&s.input, bytes.Clone(s.buffer.Bytes()), s.offset, holdsFrame)

	s.buffer.Reset()
	s.places.clear()

	s.ahead, s.held = 0, landmarkNone

	// An error that came with these bytes comes again when it lasts.
	s.err = nil
}

// add puts the next part of the FLAC stream inside an Ogg stream into the buffer.
//
// Parameters:
//   - part: the part.
//   - err: the error of reading it.
//
// Returns:
//   - error: nil when there was a part, [io.EOF] when there is none, or a read error.
func (s *source) add(part ogg.Part, err error) error {
	switch {
	case errors.Is(err, io.EOF):
		return io.EOF
	case err != nil:
		return fmt.Errorf("%w: %w", errRead, err)
	default:
	}

	if s.buffer.Len() == 0 {
		s.offset = part.Offset
	}

	s.places.add(part.Offset, len(part.Data))

	_, _ = s.buffer.Write(part.Data)

	return nil
}
