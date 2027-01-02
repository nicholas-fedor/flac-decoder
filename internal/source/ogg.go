// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// Confine makes the FLAC stream in an Ogg file end where the one around an offset ends, until [Source.Release]. In any
// file, a search then also finds the frames in the metadata of another stream.
//
// Parameters:
//   - offset: the offset in the file of a byte that the source has given.
func (s *Source) Confine(offset int64) {
	s.released = NoLimit

	if s.pages != nil {
		s.pages.Confine(offset)
	}
}

// Cut reports whether the pages of an Ogg file show that it ends before the FLAC stream in it does.
//
// Returns:
//   - bool: whether they do. It is false in a native file, and until a search has come to the end of the file.
func (s *Source) Cut() bool {
	return s.pages != nil && s.pages.Cut()
}

// Joins reports whether the pages of an Ogg file show that a frame belongs to the same stream as one before it.
//
// Another stream starts with a first page. When one with the same number comes between the frames, the pages do not
// tell. The stream can have started again there, or another one can have that number. A frame after the last page of
// the stream does not belong to it.
//
// The source has to have read on from the first frame to the second. Pages that it has jumped over do not count.
//
// Parameters:
//   - before: the offset in the file of the first frame.
//   - next: the offset of the second one.
//
// Returns:
//   - bool: whether they do. It is false in a native file.
func (s *Source) Joins(before, next int64) bool {
	return s.pages != nil && s.pages.Joins(before, next)
}

// MoveCost returns how many bytes the source reads after a move before it has found its place.
//
// Returns:
//   - int64: the number of bytes. It is 0 in a native file, where the first byte read is the one at that place.
func (s *Source) MoveCost() int64 {
	if !s.Paged() {
		return 0
	}

	return ogg.ReadSize
}

// Paged reports whether the stream is inside an Ogg file, as far as the source has read.
//
// Returns:
//   - bool: whether it is.
func (s *Source) Paged() bool {
	return s.pages != nil
}

// ProveJoined finds out whether two frames belong to the same stream of an Ogg file. It reads all pages between them
// unless those that it has met already show that they do not. The source then stands somewhere between the two.
//
// Parameters:
//   - first: the place of the first frame.
//   - next: the offset in the file of the second one.
//
// Returns:
//   - bool: whether they do. It is false in a native file.
//   - error: [ErrRead].
func (s *Source) ProveJoined(first timeline.Place, next int64) (bool, error) {
	// More pages can only show that the two are not of one stream.
	if !s.Joins(first.Offset, next) {
		return false, nil
	}

	_, err := s.StreamAt(next, first)

	return err == nil && s.Joins(first.Offset, next), err
}

// Release makes searches go on past the stream that the file starts with. Neither a marker nor the pages of an Ogg file
// stop them then.
//
// Parameters:
//   - end: the offset in the file where that stream ends, or 0 when nothing shows it. The metadata of a stream that
//     starts there or after it holds no frames for a search.
func (s *Source) Release(end int64) {
	s.markers, s.opened, s.released = NoLimit, NoLimit, end

	if s.pages != nil {
		s.pages.Release()
	}
}

// StreamAt returns the offset in the FLAC stream itself of an offset in the file. In an Ogg file, it goes there.
//
// Parameters:
//   - offset: the offset in the file.
//   - before: a place before it.
//
// Returns:
//   - int64: the offset in the FLAC stream. It is that of the end when the stream ends before.
//   - error: [ErrRead].
func (s *Source) StreamAt(offset int64, before timeline.Place) (int64, error) {
	if s.pages == nil {
		return before.Stream + offset - before.Offset, nil
	}

	s.MoveTo(before)

	var err error

	for err == nil && s.offset < offset {
		ahead, reached := s.places.before(offset)
		if reached {
			s.Pass(int(ahead))

			continue
		}

		s.Pass(s.buffer.Len())

		err = s.fill(offset)
	}

	if errors.Is(err, io.EOF) {
		return s.stream, nil
	}

	return s.stream, err
}

// Unwrap goes on with the FLAC stream inside an Ogg stream, from the first page among the unused bytes.
// [metadata.Read] calls it when it comes to a page.
//
// Parameters:
//   - head: the bytes read last, which start the page.
func (s *Source) Unwrap(head []byte) {
	// A tag with a wrong size can lead over the first pages to a later one.
	first, _ := ogg.Find(s.buffer.Bytes())

	s.Pass(min(first, s.ahead-len(head)))

	s.pages = ogg.NewReader(&s.input, bytes.Clone(s.buffer.Bytes()), s.offset, findFrame)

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
func (s *Source) add(part ogg.Part, err error) error {
	switch {
	case errors.Is(err, io.EOF):
		return io.EOF
	case err != nil:
		return fmt.Errorf("%w: %w", ErrRead, err)
	default:
	}

	if s.buffer.Len() == 0 {
		s.offset = part.Offset
	}

	s.places.add(part.Offset, len(part.Data))

	_, _ = s.buffer.Write(part.Data)

	return nil
}
