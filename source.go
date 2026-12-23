// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// source buffers the bytes of a stream that the decoder has read but not used.
type source struct {
	// input is the stream.
	input input
	// file moves the stream, or is nil for a stream that cannot seek.
	file io.Seeker
	// err is an error of the stream that no caller has seen yet, [io.EOF] once the stream has ended,
	// or nil.
	err error
	// buffer holds the unused bytes.
	buffer bytes.Buffer
	// offset is the offset in the stream of the first unused byte.
	offset int64
	// moved reports whether file has to move to the end of the unused bytes before the next read.
	moved bool
	// markers reports whether findHeader also stops at the marker that starts a stream.
	markers bool
}

// Sizes that bound what a source reads.
const (
	// syncSize is the number of bytes that hold the sync code of a header.
	syncSize = 2
	// readSize is the fewest bytes a read has room for.
	readSize = 32 << 10
	// maxEmptyReads is the most reads in a row that can give neither bytes nor an error.
	maxEmptyReads = 100
	// maxFrameSize is the size in bytes of the largest frame that STREAMINFO can describe. It bounds
	// what the decoder buffers when damage makes a frame look endless.
	maxFrameSize = 1<<24 - 1
	// maxKept is the largest buffer that is kept once the bytes in it are used. The largest frame that is
	// not damaged takes about 2 MiB, so only damage makes a larger one.
	maxKept = 8 << 20
)

// Errors of a source.
var (
	// errMarker means that the marker of a stream comes before the next frame header.
	errMarker = errors.New("stream marker")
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

// Read uses the next bytes.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the number of bytes.
//   - error: [io.EOF] when the stream has ended, or a read error.
func (s *source) Read(dst []byte) (int, error) {
	if s.buffer.Len() == 0 {
		err := s.fill()
		if err != nil {
			return 0, err
		}
	}

	return copy(dst, s.pass(len(dst))), nil
}

// Seek moves forward in a file.
//
// Parameters:
//   - offset: the number of bytes to move, which can lead past the end of the file.
//   - whence: [io.SeekCurrent].
//
// Returns:
//   - int64: the offset in the file.
//   - error: [errors.ErrUnsupported] for a stream that cannot seek and for any other whence.
func (s *source) Seek(offset int64, whence int) (int64, error) {
	if s.file == nil || whence != io.SeekCurrent {
		return 0, errors.ErrUnsupported
	}

	s.moveTo(s.offset + offset)

	return s.offset, nil
}

// fill reads once into the buffer.
//
// An error that comes with bytes waits for the next call. A read error is given once, and the call
// after it reads again.
//
// Returns:
//   - error: nil when the read gave bytes, [io.EOF] when the stream has ended, or a read error.
func (s *source) fill() error {
	if s.moved {
		_, err := s.file.Seek(s.offset+int64(s.buffer.Len()), io.SeekStart)
		if err != nil {
			return fmt.Errorf("%w: %w", errRead, err)
		}

		s.moved = false
	}

	for empty := 0; s.err == nil; empty++ {
		if empty == maxEmptyReads {
			s.err = io.ErrNoProgress

			break
		}

		if s.buffer.Cap() > maxKept && s.buffer.Len() < readSize {
			s.buffer = *bytes.NewBuffer(slices.Clone(s.buffer.Bytes()))
		}

		s.buffer.Grow(readSize)

		// A buffer that one long frame has grown must not make every later read as long.
		room := s.buffer.AvailableBuffer()

		room = room[:min(cap(room), max(readSize, s.buffer.Len()))]

		read, err := s.input.Read(room)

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

// moveTo moves to an offset in the file. The next read finds out whether the file can.
//
// Parameters:
//   - offset: the offset, which becomes that of the first unused byte.
func (s *source) moveTo(offset int64) {
	ahead := offset - s.offset
	if ahead >= 0 && ahead <= int64(s.buffer.Len()) {
		s.pass(int(ahead))

		return
	}

	s.buffer.Reset()

	s.err, s.offset, s.moved = nil, offset, true
}

// pass uses the next bytes in the buffer.
//
// Parameters:
//   - count: the number of bytes. A larger number than the buffer holds uses all of them.
//
// Returns:
//   - []byte: the bytes, which stay valid until the next read.
func (s *source) pass(count int) []byte {
	used := s.buffer.Next(count)

	s.offset += int64(len(used))

	return used
}

// unread puts used bytes back before the unused ones.
//
// Parameters:
//   - data: the bytes used last.
func (s *source) unread(data []byte) {
	if len(data) == 0 {
		return
	}

	s.buffer = *bytes.NewBuffer(slices.Concat(data, s.buffer.Bytes()))

	s.offset -= int64(len(data))
}
