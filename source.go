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
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// source buffers the bytes of a stream that the decoder has read but not used.
type source struct {
	// input is the stream.
	input input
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
	// stream is the same offset in the FLAC stream itself, which leaves out the other bytes of an Ogg file. It counts
	// on from that of the place where the source has last moved to.
	stream int64
	// ahead is the number of unused bytes that the metadata has read. They stay unused until a frame after them shows
	// that no size in the metadata was wrong.
	ahead int
	// held is what the unused bytes start with, as far as reading the metadata has shown that a search for the first
	// frame stops there.
	held landmark
	// afterMarker reports whether a search has gone past a marker since the last whole frame or move. The metadata
	// after it can hold the marker of other data, so no marker stops a search then.
	afterMarker bool
	// moved reports whether the file has to move to the end of the unused bytes before the next read.
	moved bool
	// work counts what the searches have done, and limits what they can do.
	work work
	// markers is the offset from which on a search for a frame header also stops at a marker that starts a stream, or
	// unknown when no search does.
	markers int64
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
	// what the decoder buffers when damage makes a frame look endless, or leads the metadata into the audio.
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
	if s.full() {
		return nil, errTooLarge
	}

	err := s.fill(timeline.Unknown)

	return s.buffer.Bytes(), err
}

// exhausted reports whether a search that has found nothing has gone over every byte before its limit. Otherwise it has
// come to a marker or to the end of the stream first.
//
// When no unused bytes are left in an Ogg file, the pages gone over count. One of a video can reach past the limit.
//
// Parameters:
//   - until: the offset in the file where the search stops.
//
// Returns:
//   - bool: whether it has.
func (s *source) exhausted(until int64) bool {
	if s.pages != nil && s.buffer.Len() == 0 {
		return s.pages.Offset() >= until
	}

	return s.offset >= until
}

// fill reads once into the buffer.
//
// An error that comes with bytes waits for the next call. A read error is given once, and the call
// after it reads again.
//
// Parameters:
//   - until: the offset in the file before which the next page of an Ogg stream has to start.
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
		start := s.pages.Offset()

		part, failure := s.pages.Next(until)

		// The other bytes that the reader has gone over count too, such as the pages of a video.
		s.work.done += s.pages.Offset() - start - int64(len(part.Data))

		return s.add(part, failure)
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

	err := s.input.moveTo(start)
	if err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}

	s.moved = false

	return nil
}

// full reports whether the unused bytes are as many as the decoder buffers.
//
// Returns:
//   - bool: whether they are.
func (s *source) full() bool {
	return s.buffer.Len() >= maxFrameSize || s.places.full()
}

// moveTo moves to a place in the file. The next read finds out whether the file can. A stream that cannot seek moves
// back only over unused bytes.
//
// Parameters:
//   - to: the place. The first unused byte is the first one of the stream that is not before it.
func (s *source) moveTo(to timeline.Place) {
	if s.input.file == nil && to.Offset < s.end {
		to.Offset, to.Stream = s.end, to.Stream+s.end-to.Offset
	}

	ahead, reached := s.places.before(to.Offset)

	switch {
	case reached:
		s.pass(int(ahead))
	case to.Offset < s.end || to.Offset > s.offset:
		s.buffer.Reset()
		s.places.clear()

		s.err, s.offset, s.moved = nil, to.Offset, true
	default:
		// No byte of the stream lies between the last used one and the first unused one.
	}

	s.end, s.stream = to.Offset, to.Stream
	s.ahead, s.held, s.afterMarker = 0, landmarkNone, false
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
		end, offset := s.places.pass(len(used))

		s.work.done += int64(len(used))

		s.end, s.offset, s.stream = end, offset, s.stream+int64(len(used))
		s.ahead, s.held = max(s.ahead-len(used), 0), landmarkNone
	}

	return used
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
//   - int64: the offset in the file, or the highest number there is when any page will do.
func (s *source) reach(skipped int, until int64) int64 {
	if s.buffer.Len() > skipped {
		return timeline.Unknown
	}

	return until
}

// release makes searches go on past the stream that the file starts with. Neither a marker nor the pages of an Ogg file
// stop them then.
func (s *source) release() {
	s.markers = timeline.Unknown

	if s.pages != nil {
		s.pages.Release()
	}
}
