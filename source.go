// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// source buffers the bytes of a stream that the decoder has read but not used.
type source struct {
	// reader is the stream.
	reader io.Reader
	// err is an error of the stream that no caller has seen yet, [io.EOF] once the stream has ended,
	// or nil.
	err error
	// buffer holds the unused bytes.
	buffer bytes.Buffer
}

// Sizes of reads.
const (
	// readSize is the fewest bytes a read has room for.
	readSize = 32 << 10
	// maxEmptyReads is the most reads in a row that can give neither bytes nor an error.
	maxEmptyReads = 100
	// maxFrameSize is the size in bytes of the largest frame that STREAMINFO can describe. It bounds
	// what the decoder buffers when damage makes a frame look endless.
	maxFrameSize = 1<<24 - 1
)

// Errors of a source.
var (
	// errRead means that the stream failed. The next read tries again.
	errRead = errors.New("read stream")
	// errTooLarge means that a frame does not end within the size of the largest one.
	errTooLarge = errors.New("frame over 16 MiB")
)

// More reads more bytes after the unused ones.
//
// Returns:
//   - []byte: the unused bytes, which start at the same byte as before.
//   - error: [io.EOF] when the stream has ended, a read error, or an error when the unused bytes
//     already fill the largest frame.
func (s *source) More() ([]byte, error) {
	if s.buffer.Len() >= maxFrameSize {
		return nil, errTooLarge
	}

	err := s.fill()

	return s.buffer.Bytes(), err
}

// fill reads once into the buffer.
//
// An error that comes with bytes waits for the next call. A read error is given once, and the call
// after it reads again.
//
// Returns:
//   - error: nil when the read gave bytes, [io.EOF] when the stream has ended, or a read error.
func (s *source) fill() error {
	for empty := 0; s.err == nil; empty++ {
		if empty == maxEmptyReads {
			s.err = io.ErrNoProgress

			break
		}

		s.buffer.Grow(readSize)

		room := s.buffer.AvailableBuffer()

		room = room[:cap(room)]

		read, err := s.reader.Read(room)

		s.err = err

		if read > 0 {
			_, _ = s.buffer.Write(room[:read])

			return nil
		}
	}

	if errors.Is(s.err, io.EOF) {
		return io.EOF
	}

	err := fmt.Errorf("%w: %w", errRead, s.err)

	s.err = nil

	return err
}

// findHeader moves to the next frame header.
//
// Parameters:
//   - ctx: cancels the search between two reads.
//
// Returns:
//   - frame.Header: the header, which the unused bytes start with.
//   - error: [io.EOF] when no whole header is left, a read error, or the context's error. After
//     [io.EOF], the unused bytes are the start of a header that the stream ends inside, or empty.
func (s *source) findHeader(ctx context.Context) (frame.Header, error) {
	var none frame.Header

	for ctx.Err() == nil {
		skipped, header, found := frame.Find(s.buffer.Bytes(), nil)
		s.buffer.Next(skipped)

		if found {
			return header, nil
		}

		err := s.fill()
		if err != nil {
			return none, err
		}
	}

	return none, fmt.Errorf("find frame: %w", ctx.Err())
}
