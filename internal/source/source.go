// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Source reads a stream and keeps the bytes that the decoder has not used yet.
type Source struct {
	// err is an error of the stream that no caller has seen yet, [io.EOF] once the stream has ended,
	// or nil.
	err error
	// pages reads the FLAC stream inside an Ogg stream, or is nil for a native one.
	pages *ogg.Reader
	// strays holds the offsets of markers whose metadata has led nowhere, in order. No search follows them again.
	strays []int64
	// input is the stream.
	input input
	// places tells where in the file the unused bytes are.
	places places
	// buffer holds the unused bytes.
	buffer bytes.Buffer
	// declared is the STREAMINFO that a search has gone past since the last used frame, or the zero StreamInfo. A move
	// forgets it.
	declared metadata.StreamInfo
	// Work counts what the searches have done, and limits what they can do.
	Work Work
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
	// markers is the offset from which on a search for a frame header also stops at a marker that starts a stream, or
	// [NoLimit] when no search does.
	markers int64
	// opened is the offset after the marker of the stream while its first frame is still to come, or [NoLimit]. Another
	// stream can start at a later marker.
	opened int64
	// released is the offset from which on searches follow the metadata of another stream, or [NoLimit] when none does.
	released int64
	// stop is the offset where a search for a frame header ends when its own limit is not before that, or [NoLimit].
	stop int64
	// most is the count of the work at which such a search ends too, or [NoLimit].
	most int64
	// afterMarker reports whether a search has gone past a marker since the last whole frame or move. The metadata
	// after it can hold the marker of other data, so no marker stops a search then.
	afterMarker bool
	// trust tells what the next marker is, for a search that notes the STREAMINFO of another stream.
	trust trust
	// moved reports whether the file has to move to the end of the unused bytes before the next read.
	moved bool
}

// NoLimit is the offset that is after every byte. A search with it as the limit goes on to the end of the stream.
const NoLimit int64 = math.MaxInt64

// Sizes that bound what a source reads.
const (
	// syncSize is the number of bytes that hold the sync code of a header.
	syncSize = 2
	// startHeaderSize is the number of bytes that show the start of a stream. They are its marker and the header of its
	// first metadata block.
	startHeaderSize = 8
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
	// ErrRead means that the stream failed. The next read tries again.
	ErrRead = errors.New("read stream")
	// errTooLarge means that a frame does not end within the size of the largest one, or goes on over too many
	// pages.
	errTooLarge = errors.New("frame too large")
)

// New returns a source for a stream that cannot seek.
//
// Its searches stop at the marker that starts the stream until [metadata.Read] has read one.
//
// Parameters:
//   - ctx: cancels the reads until the first search has a context of its own.
//   - src: the stream.
//
// Returns:
//   - *Source: the source, at the first byte.
func New(ctx context.Context, src io.Reader) *Source {
	return &Source{
		err:         nil,
		pages:       nil,
		input:       input{reader: src, ctx: ctx, file: nil, offset: 0, size: 0},
		places:      places{runs: nil, used: 0},
		declared:    metadata.StreamInfo{},
		buffer:      bytes.Buffer{},
		Work:        Work{Done: 0, allowed: 0},
		offset:      0,
		end:         0,
		stream:      0,
		ahead:       0,
		held:        landmarkNone,
		markers:     0,
		opened:      NoLimit,
		strays:      nil,
		released:    NoLimit,
		stop:        NoLimit,
		most:        NoLimit,
		afterMarker: false,
		trust:       trustNone,
		moved:       false,
	}
}

// NewFile returns a source for a file. It moves the file to its end to find the size.
//
// Its searches stop at markers as those of [New] do.
//
// Parameters:
//   - ctx: cancels the reads until the first search has a context of its own.
//   - src: the file.
//
// Returns:
//   - *Source: the source, at the first byte.
//   - error: a seek error.
func NewFile(ctx context.Context, src io.ReadSeeker) (*Source, error) {
	size, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek stream: %w", err)
	}

	file := New(ctx, src)

	file.input.file, file.input.size, file.moved = src, size, true

	return file, nil
}

// Bytes returns the unused bytes.
//
// Returns:
//   - []byte: the bytes, which stay valid until the next read.
func (s *Source) Bytes() []byte {
	return s.buffer.Bytes()
}

// End returns where the last used byte ends.
//
// Returns:
//   - timeline.Place: the place after that byte, or where the source has moved since. The sample is not known. In an
//     Ogg file, the first unused byte can be in a later page.
func (s *Source) End() timeline.Place {
	return timeline.Place{Offset: s.end, Sample: timeline.Unknown, Stream: s.stream}
}

// EndAfter returns where some of the next bytes end. It uses none of them.
//
// Parameters:
//   - count: the number of bytes, at least one and at most as many as there are.
//
// Returns:
//   - int64: the offset in the file after the last of them.
func (s *Source) EndAfter(count int) int64 {
	return s.places.after(count)
}

// Mark returns the point where the source is.
//
// Returns:
//   - Mark: the point.
func (s *Source) Mark() Mark {
	return Mark{place: s.End(), declared: s.declared, trust: s.trust}
}

// More reads more bytes after the unused ones.
//
// Returns:
//   - []byte: the unused bytes, which start at the same byte as before.
//   - error: [io.EOF] when the stream has ended, [ErrRead], or an error when a frame cannot hold more than the
//     unused bytes.
func (s *Source) More() ([]byte, error) {
	if s.full() {
		return nil, errTooLarge
	}

	err := s.fill(NoLimit)

	return s.buffer.Bytes(), err
}

// MoveTo moves to a place in the file. The next read finds out whether the file can. A stream that cannot seek moves
// back only over unused bytes, and goes on counting its bytes as before.
//
// Parameters:
//   - to: the place. The first unused byte is the first one of the stream that is not before it.
func (s *Source) MoveTo(to timeline.Place) {
	if s.input.file == nil && to.Offset < s.end {
		to.Offset, to.Stream = s.end, s.stream
	}

	ahead, reached := s.places.before(to.Offset)

	switch {
	case reached:
		s.Pass(int(ahead))
	case to.Offset < s.end || to.Offset > s.offset:
		s.buffer.Reset()
		s.places.clear()

		s.err, s.offset, s.moved = nil, to.Offset, true
	default:
		// No byte of the stream lies between the last used one and the first unused one.
	}

	s.end, s.stream = to.Offset, to.Stream
	s.ahead, s.held, s.afterMarker = 0, landmarkNone, false
	s.declared, s.trust = metadata.StreamInfo{}, trustNone
}

// Pass uses the next bytes in the buffer.
//
// Parameters:
//   - count: the number of bytes. A larger number than the buffer holds uses all of them.
func (s *Source) Pass(count int) {
	used := len(s.buffer.Next(count))
	if used == 0 {
		return
	}

	s.end, s.offset = s.places.pass(used)

	s.stream += int64(used)
	s.Work.Done += int64(used)

	s.ahead, s.held = max(s.ahead-used, 0), landmarkNone
}

// Place returns where the first unused byte is.
//
// Returns:
//   - timeline.Place: its place, or where the next read goes on when there is none. The sample is not known.
func (s *Source) Place() timeline.Place {
	return timeline.Place{Offset: s.offset, Sample: timeline.Unknown, Stream: s.stream}
}

// Return moves back to a point, and knows again what it knew there of the stream that follows.
//
// Parameters:
//   - mark: the point.
func (s *Source) Return(mark Mark) {
	s.MoveTo(mark.place)

	s.declared, s.trust = mark.declared, mark.trust
}

// Seekable reports whether the source is a file, which can move back.
//
// Returns:
//   - bool: whether it is. It is false for a nil source, which a zero decoder has.
func (s *Source) Seekable() bool {
	return s != nil && s.input.file != nil
}

// Size returns the size of the file.
//
// Returns:
//   - int64: the size in bytes that the file gives, or the real one once a read has met the end before that. It is 0
//     for a stream that cannot seek.
func (s *Source) Size() int64 {
	return s.input.size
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
func (s *Source) fill(until int64) error {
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
		s.Work.Done += s.pages.Offset() - start - int64(len(part.Data))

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

	err = fmt.Errorf("%w: %w", ErrRead, s.err)

	s.err = nil

	return err
}

// follow moves the file to where the next read goes on, when it is somewhere else.
//
// Returns:
//   - error: an error of the move, which the next call repeats.
func (s *Source) follow() error {
	if !s.moved {
		return nil
	}

	start := s.offset
	if s.pages != nil {
		start = s.pages.MoveTo(start)
	}

	err := s.input.moveTo(start)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRead, err)
	}

	s.moved = false

	return nil
}

// full reports whether the unused bytes are as many as the decoder buffers.
//
// Returns:
//   - bool: whether they are.
func (s *Source) full() bool {
	return s.buffer.Len() >= maxFrameSize || s.places.full()
}
