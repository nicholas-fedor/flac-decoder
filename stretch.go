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
	// before is where the frame before the last one starts, once the stretch has two.
	before place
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
	// restarted reports whether the frames of its origin start again here with the number 0. They are more than
	// silence, and no marker comes right before them.
	restarted bool
	// marked reports whether a marker comes right after the last frame, or after the damaged ones that follow it.
	marked bool
}

// Limits of the stretches in a file.
const (
	// maxStretches is the most stretches that are told apart. In a file with more, the numbers are no guide. The work
	// to tell them apart grows faster than their number.
	maxStretches = 256
	// maxBreaks is the most places passed where a number does not go on from the one before. One or two frames are
	// decoded at each.
	maxBreaks = 4096
)

// add puts a frame at the end of the stretch.
//
// Parameters:
//   - header: the frame's header.
//   - offset: where it starts.
func (s *stretch) add(header frame.Header, offset int64) {
	s.before = s.last.place
	s.last = mark{offset: offset, sample: header.FirstSample(s.step), header: header}
	s.next = s.last.sample + unit(header, s.step)
	s.end = place{offset: offset, sample: s.last.sample + int64(header.BlockSize)}
	s.until = offset + 1
}

// bytes returns how many bytes the frames take up. Those between them and the next stretch do not count.
//
// Returns:
//   - int64: about that number.
func (s *stretch) bytes() int64 {
	return s.end.offset - s.first.offset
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

	return !countsFrames(s.last.header, s.step) || size == s.first.header.BlockSize && header.BlockSize <= size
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
// their place. Numbers that jump to those of another file have few bytes between them.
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
	if countsFrames(header, s.step) && header.BlockSize < s.first.header.BlockSize && next.last != next.first {
		return false
	}

	size := s.size()

	// The missing frames can be as small as those of either stretch. A single frame does not show that size.
	if next.last != next.first {
		size = min(size, next.size())
	}

	return accounts(lost, missing/unit(s.last.header, s.step), size)
}

// meets reports whether another stretch can have frames with the same numbers.
//
// Parameters:
//   - other: the other stretch. Its numbers count the same.
//
// Returns:
//   - bool: whether it can.
func (s *stretch) meets(other *stretch) bool {
	return s.first.sample < other.next && other.first.sample < s.next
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
	common := max(min(s.next, to)-max(s.first.sample, from), 0)

	return int64(float64(s.bytes()) * float64(common) / float64(s.next-s.first.sample))
}

// size returns how many bytes a frame takes up.
//
// Returns:
//   - int64: the mean size of the frames before the last one, or the size of the only one.
func (s *stretch) size() int64 {
	frames := (s.last.sample - s.first.sample) / unit(s.last.header, s.step)
	if frames == 0 {
		return s.bytes()
	}

	return (s.last.offset - s.first.offset) / frames
}

// yield moves the last frame to the start of the next stretch when it belongs there.
//
// Only the last block of a stream is shorter than the others. When the numbers go on right after such a block with
// others of its size, it is the first one of foreign frames.
//
// Parameters:
//   - next: the next stretch. Its numbers count the same.
func (s *stretch) yield(next *stretch) {
	size, first := s.last.header.BlockSize, next.first
	if s.marked || s.fits(first.header) || size != first.header.BlockSize || first.sample != s.next {
		return
	}

	next.first = s.last

	// As far as a stretch counts it, the frame before that one differs from the first one only in its number.
	header := s.first.header

	header.Number = s.before.sample / int64(s.step)

	s.add(header, s.before.offset)

	s.end.offset, s.until = next.first.offset, next.first.offset
}

// accounts reports whether some bytes can have held the frames that are missing. One more frame can be gone without a
// trace.
//
// Parameters:
//   - lost: the number of bytes.
//   - missing: the number of frames.
//   - size: the mean size of a frame in bytes.
//
// Returns:
//   - bool: whether they can. Frames differ in size, so half the bytes are enough.
func accounts(lost, missing, size int64) bool {
	return (missing-1)*size <= half*lost
}

// begin returns the stretch that starts with the frame decoded last.
//
// Parameters:
//   - step: the number of samples that one step of its number stands for, unless the frame after it shows another one.
//
// Returns:
//   - stretch: a stretch of that frame alone. When the stream has ended, it only starts at the limit.
func (d *Decoder) begin(step int) stretch {
	var next stretch

	next.first.place = d.limit

	if d.end == nil {
		next.step = step

		next.add(d.position.last, d.current)

		next.first, next.end.offset = next.last, d.past().offset
	}

	return next
}

// bound sets where a stretch ends, once the decoder has looked for the next one.
//
// Parameters:
//   - row: the stretch.
//   - next: the one after it, which only starts at the limit when the stream has ended.
func (d *Decoder) bound(row, next *stretch) {
	row.until = next.first.offset

	switch {
	case d.end == nil:
		// Only a decode of the last frame would show where it ends.
		row.end.offset = min(row.last.offset+row.size(), row.until)
	case d.current <= row.last.offset && d.confirmed(d.limit.sample):
		// The silence for damaged frames can take the stream to the length in STREAMINFO. A frame of another format
		// ends the stream before the limit, and the decoder then stands after that frame.
		row.end = d.limit
	default:
	}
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

		// The metadata after a marker has ended before a frame, so the next marker counts again.
		d.source.afterMarker = false

		d.source.pass(1)

		header, err = d.nextHeader(ctx, d.limit.offset)
	}

	// Without a header, no whole frame is left either.
	if errors.Is(err, errRead) {
		return err
	}

	return nil
}

// proceed decodes the next whole frame after a stretch. The silence for damaged frames between the two belongs to the
// stretch when the numbers go down there.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - row: the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) proceed(ctx context.Context, row *stretch) error {
	d.position.standAfter(row.last.header, row.step)

	err := d.nextFrame(ctx, d.limit.offset)
	if err != nil || len(d.block.channels) > 0 {
		return err
	}

	row.end.sample = d.position.next

	row.marked = d.source.afterMarker

	// The decoder has stayed before a marker or a frame whose number goes down.
	return d.nextFrame(ctx, d.limit.offset)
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
//   - survey: the stretches, at least one. The origins of the last ones are not known yet.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) stretches(ctx context.Context) (survey, error) {
	d.moveTo(place{offset: d.first, sample: unknown})

	err := d.nextFrame(ctx, d.limit.offset)

	// Foreign frames can have blocks of another size, so the numbers go on counting what they do here.
	step := d.position.step
	row := d.begin(step)
	found := survey{
		stretches: []stretch{row}, origins: nil,
		total: d.total, traced: 0, start: d.audio.sample, compared: 0, crowded: false,
	}

	if err != nil {
		return found, err
	}

	for range maxBreaks {
		last := &found.stretches[len(found.stretches)-1]

		err = d.extend(ctx, last)
		if err != nil {
			return found, err
		}

		err = d.proceed(ctx, last)
		if err != nil {
			return found, err
		}

		row = d.begin(step)

		d.bound(last, &row)

		if d.end != nil {
			return found, nil //nolint:nilerr // The end of the stream is no failure.
		}

		over, err := d.ends(ctx, &found, &row)
		if err != nil || over {
			return found, err
		}

		if !found.add(row) {
			break
		}
	}

	found.crowded = true

	return found, nil
}
