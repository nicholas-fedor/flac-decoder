// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// stretch is a row of frames whose numbers go on from one to the next. Some can be missing where the file is damaged.
type stretch struct {
	// imprints are those of the first eight whole frames, once a comparison has needed them.
	imprints []imprint
	// first is the first frame.
	first timeline.Frame
	// last is the last one. Only its header is known to be whole.
	last timeline.Frame
	// before is where the frame before the last one starts, once the stretch has two.
	before timeline.Place
	// end is about where the last frame ends, and the index of the first sample after it.
	end timeline.Place
	// next is the index that the number after the last one stands for.
	next int64
	// until is an offset after the last frame, up to which no other whole frame starts.
	until int64
	// step is what the numbers count. Those that count frames count in the blocks of the stream that the file starts
	// with, whatever size their own have.
	step timeline.Numbering
	// origin is the index of the origin of the frames.
	origin int
	// foreign reports whether one of the frames differs from the one that the stream has in its place.
	foreign bool
	// restarted reports whether the frames of its origin start again here with the number 0. They are more than
	// silence, and no marker comes right before them.
	restarted bool
	// marked reports whether a marker comes right after the last frame, or after the damaged ones that follow it.
	marked bool
}

// add puts a frame at the end of the stretch.
//
// Parameters:
//   - next: the frame. The stretch takes its index from its number.
func (s *stretch) add(next timeline.Frame) {
	s.before, s.last = s.last.Place, timeline.Frame{Place: next.Counted(s.step), Header: next.Header}
	s.next = s.last.Sample + s.step.Unit(next.Header)
	s.end, s.until = s.last.Place, next.Offset+1

	s.end.Sample = s.step.After(next.Header)
}

// bytes returns how many bytes the frames take up. Those between them and the next stretch do not count.
//
// Returns:
//   - int64: about that number.
func (s *stretch) bytes() int64 {
	return s.end.Since(s.first.Place)
}

// count finds out what the numbers count from the header after the first frame. Two frames have shown it already.
//
// Parameters:
//   - header: that header.
func (s *stretch) count(header frame.Header) {
	step := s.step.Revised(s.first.Header, header)
	if step == s.step || s.last != s.first {
		return
	}

	s.step = step
	s.first.Place = s.first.Counted(s.step)

	s.add(s.first)
}

// fits reports whether a frame can come after the last one with its block size.
//
// Where the numbers count frames, only the last block of a stream is shorter than the others.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it can.
func (s *stretch) fits(header frame.Header) bool {
	size := s.last.Header.BlockSize

	return !s.step.CountsFrames(s.last.Header) || size == s.first.Header.BlockSize && header.BlockSize <= size
}

// goesOn reports whether a header is the next one of the stretch.
//
// Parameters:
//   - header: the header.
//
// Returns:
//   - bool: whether it is.
func (s *stretch) goesOn(header frame.Header) bool {
	return header.Variable == s.last.Header.Variable && s.step.First(header) == s.next && s.fits(header)
}

// leads reports whether another stretch can go on where this one ends.
//
// The frames between the two are then missing. Damaged frames leave their bytes in the file, and foreign ones can take
// their place. Numbers that jump to those of another file have few bytes between them.
//
// Parameters:
//   - next: the other stretch.
//   - lost: the number of bytes between the two that the missing frames can have had.
//
// Returns:
//   - bool: whether it can.
func (s *stretch) leads(next *stretch, lost int64) bool {
	header := next.first.Header
	missing := next.first.Sample - s.next

	if missing < 0 || next.step != s.step || header.Variable != s.first.Header.Variable || !s.fits(header) {
		return false
	}

	// No frame comes after a shorter block.
	if s.step.CountsFrames(header) && header.BlockSize < s.first.Header.BlockSize && next.last != next.first {
		return false
	}

	size := s.size()

	// The missing frames can be as small as those of either stretch. A single frame does not show that size.
	if next.last != next.first {
		size = min(size, next.size())
	}

	return s.step.Accounts(s.last.Header, missing, lost, size)
}

// scope returns the part of the file that the stretch takes up.
//
// Parameters:
//   - stream: the scope that the stretch is in.
//
// Returns:
//   - timeline.Scope: the part, with what the numbers in it count.
func (s *stretch) scope(stream *timeline.Scope) timeline.Scope {
	return stream.Within(s.first.Place, timeline.Place{Offset: s.last.Offset + 1, Sample: s.next, Stream: 0}, s.step)
}

// share returns how many bytes the samples between two indexes take up.
//
// Parameters:
//   - from: the index of the first one.
//   - to: the index after the last one.
//
// Returns:
//   - int64: about that number. It is 0 when the stretch has none of them.
func (s *stretch) share(from, to int64) int64 {
	common := max(min(s.next, to)-max(s.first.Sample, from), 0)

	return int64(float64(s.bytes()) * float64(common) / float64(s.next-s.first.Sample))
}

// size returns how many bytes a frame takes up.
//
// Returns:
//   - int64: the mean size of the frames before the last one, or the size of the only one.
func (s *stretch) size() int64 {
	frames := (s.last.Sample - s.first.Sample) / s.step.Unit(s.last.Header)
	if frames == 0 {
		return s.bytes()
	}

	return s.last.Since(s.first.Place) / frames
}

// yield moves the last frame to the start of the next stretch when it belongs there.
//
// Only the last block of a stream is shorter than the others. When the numbers go on right after such a block with
// others of its size, it is the first one of foreign frames.
//
// Parameters:
//   - next: the next stretch. Its numbers count the same.
func (s *stretch) yield(next *stretch) {
	size, first := s.last.Header.BlockSize, next.first
	if s.marked || s.fits(first.Header) || size != first.Header.BlockSize || first.Sample != s.next {
		return
	}

	next.first = s.last

	// As far as a stretch counts it, the frame before that one differs from the first one only in its number.
	header := s.first.Header

	header.Number = s.before.Sample / int64(s.step)

	s.add(timeline.Frame{Place: s.before, Header: header})

	s.end.Offset, s.end.Stream, s.until = next.first.Offset, next.first.Stream, next.first.Offset
}
