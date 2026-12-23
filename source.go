// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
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
	// pages reads the FLAC stream inside an Ogg stream, or is nil for a native one.
	pages *ogg.Reader
	// places tells where in the file the unused bytes are.
	places places
	// buffer holds the unused bytes.
	buffer bytes.Buffer
	// offset is the offset in the file of the first unused byte. When there is none, it is where the next read
	// goes on.
	offset int64
	// end is the offset in the file after the last used byte, or where the source has moved since. In an Ogg
	// stream, the first unused byte can be in a later page.
	end int64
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
	// errRead means that the stream failed. The next read tries again.
	errRead = errors.New("read stream")
	// errTooLarge means that a frame does not end within the size of the largest one, or goes on over too many
	// pages.
	errTooLarge = errors.New("frame too large")
)

// More reads more bytes after the unused ones.
//
// Returns:
//   - []byte: the unused bytes, which start at the same byte as before.
//   - error: [io.EOF] when the stream has ended, a read error, or an error when a frame cannot hold more than the
//     unused bytes.
func (s *source) More() ([]byte, error) {
	if s.buffer.Len() >= maxFrameSize || s.places.full() {
		return nil, errTooLarge
	}

	err := s.fill(unknown)

	return s.buffer.Bytes(), err
}

// Read uses the next bytes of the metadata.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the number of bytes.
//   - error: [io.EOF] when the stream has ended or its audio starts, as far as an Ogg stream shows it, or a read
//     error.
func (s *source) Read(dst []byte) (int, error) {
	if s.buffer.Len() == 0 {
		err := s.fillMetadata()
		if err != nil {
			return 0, err
		}
	}

	return copy(dst, s.pass(len(dst))), nil
}

// Seek moves forward in a native file.
//
// Parameters:
//   - offset: the number of bytes to move, which can lead past the end of the file.
//   - whence: [io.SeekCurrent].
//
// Returns:
//   - int64: the offset in the file.
//   - error: [errors.ErrUnsupported] for any other whence, for a stream that cannot seek and for an Ogg stream,
//     whose pages do not show how far to move.
func (s *source) Seek(offset int64, whence int) (int64, error) {
	if s.file == nil || s.pages != nil || whence != io.SeekCurrent {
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
// Parameters:
//   - until: the offset in the file before which the next page of an Ogg stream has to start, when no unused bytes
//     are left. What they start can go on in any page.
//
// Returns:
//   - error: nil when the read gave bytes, [io.EOF] when the stream has ended or has no such page, or a read error.
func (s *source) fill(until int64) error {
	err := s.follow()
	if err != nil {
		return err
	}

	if s.buffer.Cap() > maxKept && s.buffer.Len() < readSize {
		s.buffer = *bytes.NewBuffer(slices.Clone(s.buffer.Bytes()))
	}

	if s.pages != nil {
		if s.buffer.Len() > 0 {
			until = unknown
		}

		return s.add(s.pages.Next(until))
	}

	for empty := 0; s.err == nil; empty++ {
		if empty == maxEmptyReads {
			s.err = io.ErrNoProgress

			break
		}

		s.buffer.Grow(readSize)

		// A buffer that one long frame has grown must not make every later read as long.
		room := s.buffer.AvailableBuffer()

		room = room[:min(cap(room), max(readSize, s.buffer.Len()))]

		var read int

		read, s.err = s.input.Read(room)
		if read > 0 {
			s.places.add(s.offset+int64(s.buffer.Len()), read)

			_, _ = s.buffer.Write(room[:read])

			return nil
		}
	}

	if errors.Is(s.err, io.EOF) {
		return io.EOF
	}

	err = fmt.Errorf("%w: %w", errRead, s.err)

	s.err = nil

	return err
}

// follow moves the file to where the next read goes on, when it is somewhere else.
//
// Returns:
//   - error: an error of the move, which the next call repeats.
func (s *source) follow() error {
	if !s.moved {
		return nil
	}

	start := s.offset
	if s.pages != nil {
		start = s.pages.MoveTo(start)
	}

	_, err := s.file.Seek(start, io.SeekStart)
	if err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}

	s.moved = false

	return nil
}

// moveTo moves to an offset in the file. The next read finds out whether the file can.
//
// Parameters:
//   - offset: the offset. The first unused byte is the first one of the stream that is not before it.
func (s *source) moveTo(offset int64) {
	ahead, reached := s.places.before(offset)

	switch {
	case reached:
		s.pass(int(ahead))
	case offset < s.end || offset > s.offset:
		s.buffer.Reset()
		s.places.clear()

		s.err, s.offset, s.moved = nil, offset, true
	default:
		// No byte of the stream lies between the last used one and the first unused one.
	}

	s.end = offset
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
	if len(used) > 0 {
		s.end, s.offset = s.places.pass(len(used))
	}

	return used
}

// reach reads more bytes when none are left, so that the offset is that of a byte.
//
// Returns:
//   - error: nil when there is one, [io.EOF] when the stream has ended, or a read error.
func (s *source) reach() error {
	if s.buffer.Len() > 0 {
		return nil
	}

	return s.fill(unknown)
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
	s.places.putBack(s.end, len(data))

	s.offset -= int64(len(data))

	s.end = s.offset
}
