// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// stretch is a row of frames whose numbers go on from one to the next. Some can be missing where the file is damaged.
type stretch struct {
	// imprints are those of the first eight whole frames, once a comparison has needed them.
	imprints []imprint
	// first is the first frame.
	first mark
	// last is the last one. Only its header is known to be whole.
	last mark
	// end is about where the last frame ends, and the index of the first sample after it.
	end place
	// next is the index that the number after the last one stands for.
	next int64
	// until is an offset after the last frame, up to which no other whole frame starts.
	until int64
	// step is the number of samples that one step of a number stands for. Numbers that count frames count in the
	// blocks of the stream that the file starts with, whatever size their own have.
	step int
	// origin is the index of the origin of the frames.
	origin int
	// foreign reports whether one of the frames differs from the one that the stream has in its place.
	foreign bool
}

// Limits of the stretches in a file.
const (
	// maxStretches is the most stretches that are told apart. In a file with more, the numbers are no guide. Each one
	// is compared with all those before it, so a crafted file could make that take long.
	maxStretches = 16
	// maxBreaks is the most frames that are decoded because their number does not go on from the one before.
	maxBreaks = 4096
)

// add puts a frame at the end of the stretch.
//
// Parameters:
//   - header: the frame's header.
//   - offset: where it starts.
func (s *stretch) add(header frame.Header, offset int64) {
	s.last = mark{offset: offset, sample: header.FirstSample(s.step), header: header}
	s.next = s.last.sample + s.unit()
	s.end = place{offset: offset, sample: s.last.sample + int64(header.BlockSize)}
	s.until = offset + 1
}

// count finds out what the numbers count from the header after the first frame. Two frames have shown it already.
//
// Parameters:
//   - header: that header.
func (s *stretch) count(header frame.Header) {
	size, ahead := s.first.header.BlockSize, header.Number-s.first.header.Number

	switch {
	case header.Variable || s.first.header.Variable || s.last != s.first:
		return
	case ahead == int64(size):
		s.step = 1
	case ahead == 1 && s.step == 1:
		s.step = size
	default:
		return
	}

	s.first.sample = s.first.header.FirstSample(s.step)

	s.add(s.first.header, s.first.offset)
}

// countsFrames reports whether the numbers count frames. Otherwise they count samples.
//
// Returns:
//   - bool: whether they do.
func (s *stretch) countsFrames() bool {
	return s.step > 1 && !s.last.header.Variable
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
	size := s.last.header.BlockSize

	return !s.countsFrames() || size == s.first.header.BlockSize && header.BlockSize <= size
}

// goesOn reports whether a header is the next one of the stretch.
//
// Parameters:
//   - header: the header.
//
// Returns:
//   - bool: whether it is.
func (s *stretch) goesOn(header frame.Header) bool {
	return header.Variable == s.last.header.Variable && header.FirstSample(s.step) == s.next && s.fits(header)
}

// leads reports whether another stretch can go on where this one ends.
//
// The frames between the two are then missing. Damaged frames leave their bytes in the file, and foreign ones can take
// their place. Numbers that jump to those of another file have few bytes between them. One frame can be gone without a
// trace.
//
// Parameters:
//   - next: the other stretch.
//   - lost: the number of bytes between the two that the missing frames can have had.
//
// Returns:
//   - bool: whether it can.
func (s *stretch) leads(next *stretch, lost int64) bool {
	header := next.first.header
	missing := next.first.sample - s.next

	if missing < 0 || next.step != s.step || header.Variable != s.first.header.Variable || !s.fits(header) {
		return false
	}

	// No frame comes after a shorter block.
	if s.countsFrames() && header.BlockSize < s.first.header.BlockSize && next.last != next.first {
		return false
	}

	// Frames differ in size, so half the bytes are enough.
	return (missing/s.unit()-1)*s.size() <= half*lost
}

// raise moves the end of the stretch up to a place, unless it goes further already.
//
// Parameters:
//   - end: the place.
func (s *stretch) raise(end place) {
	if end.sample > s.next {
		s.end, s.next = end, end.sample
	}
}

// size returns how many bytes a frame takes up.
//
// Returns:
//   - int64: the mean size of the frames before the last one, or the size of the only one.
func (s *stretch) size() int64 {
	frames := (s.last.sample - s.first.sample) / s.unit()
	if frames == 0 {
		return s.end.offset - s.first.offset
	}

	return (s.last.offset - s.first.offset) / frames
}

// unit returns how far the index goes up from one frame to the next.
//
// Returns:
//   - int64: the number of samples.
func (s *stretch) unit() int64 {
	if s.countsFrames() {
		return int64(s.step)
	}

	return int64(s.last.header.BlockSize)
}

// begin decodes the next whole frame, which can start another stretch.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - stretch: a stretch of that frame alone. When the stream has ended, it only starts at the limit.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) begin(ctx context.Context) (stretch, error) {
	var next stretch

	d.position.moveTo(unknown)

	next.first.place = d.limit

	err := d.nextFrame(ctx, d.limit.offset)
	if err != nil || d.end != nil {
		return next, err
	}

	next.step = d.position.step

	next.add(d.position.last, d.current)

	next.first, next.end = next.last, d.past()

	return next, nil
}

// extend adds the frames to a stretch whose headers go on from it.
//
// Parameters:
//   - ctx: cancels the search for the headers.
//   - row: the stretch. The decoder stands after its last frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) extend(ctx context.Context, row *stretch) error {
	header, err := d.nextHeader(ctx, d.limit.offset)
	if err == nil {
		row.count(header)
	}

	for err == nil && row.goesOn(header) && infoOf(header) == d.info {
		row.add(header, d.source.offset)

		// The metadata of a copy has ended before a frame of the stream, so the next marker counts again.
		d.source.afterCopy = false

		d.source.pass(1)

		header, err = d.nextHeader(ctx, d.limit.offset)
	}

	// Without a header, no whole frame is left either.
	if errors.Is(err, errRead) {
		return err
	}

	return nil
}

// stretches goes through the headers of all frames up to the limit, or up to the start of another stream.
//
// It decodes only the frames whose number does not go on from the one before. The bytes inside a frame can look like a
// header.
//
// Parameters:
//   - ctx: cancels the search for the headers.
//
// Returns:
//   - []stretch: the stretches, at least one. When there are too many, the last one goes up to the limit.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) stretches(ctx context.Context) ([]stretch, error) {
	d.moveTo(place{offset: d.first, sample: unknown})

	row, err := d.begin(ctx)
	if err != nil {
		return nil, err
	}

	found := []stretch{row}

	for range maxBreaks {
		last := &found[len(found)-1]

		err = d.extend(ctx, last)
		if err != nil {
			return nil, err
		}

		row, err = d.begin(ctx)
		last.until = row.first.offset

		if err != nil || d.end != nil {
			return found, err
		}

		// Only a decode of the last frame would show where it ends.
		last.end.offset = min(last.last.offset+last.size(), row.first.offset)

		if row.first.sample != last.next && d.starts(last.last, last.end.sample) {
			return found, nil
		}

		if last.leads(&row, row.first.offset-last.end.offset) {
			last.add(row.last.header, row.last.offset)

			continue
		}

		if len(found) == maxStretches {
			break
		}

		found = append(found, row)
	}

	found[len(found)-1].raise(d.limit)

	return found, nil
}
