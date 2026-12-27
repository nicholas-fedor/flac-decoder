// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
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
	size, ahead := s.first.Header.BlockSize, header.Number-s.first.Header.Number

	switch {
	case header.Variable || s.first.Header.Variable || s.last != s.first:
		return
	case ahead == int64(size):
		s.step = 1
	case ahead == 1 && s.step == 1:
		s.step = timeline.Numbering(size)
	default:
		return
	}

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
	return header.Variable == s.last.Header.Variable && header.FirstSample(int(s.step)) == s.next && s.fits(header)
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

// begin returns the stretch that starts with the frame decoded last.
//
// Parameters:
//   - step: what its number counts, unless the frame after it shows something else.
//
// Returns:
//   - stretch: a stretch of that frame alone. When the stream has ended, it only starts at the limit.
func (d *Decoder) begin(step timeline.Numbering) stretch {
	var next stretch

	next.first.Place = d.walk.Position.Limit

	if d.walk.End() == nil {
		next.step = step

		next.add(d.walk.Frame())

		next.first, next.end.Offset, next.end.Stream = next.last, d.walk.Past().Offset, d.walk.Past().Stream
	}

	return next
}

// bound sets where a stretch ends, once the decoder has looked for the next one.
//
// Parameters:
//   - row: the stretch.
//   - next: the one after it, which only starts at the limit when the stream has ended.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) bound(row, next *stretch) error {
	var err error

	row.until = next.first.Offset

	switch {
	case d.walk.End() == nil:
		// Only a decode of the last frame would show where it ends.
		row.end.Offset = min(row.last.Offset+row.size(), row.until)
		row.end.Stream = min(row.last.Stream+row.size(), next.first.Stream)
	case d.walk.Current() <= row.last.Offset && d.walk.Position.Complete():
		// The silence for damaged frames can take the stream to the length in STREAMINFO. A frame of another format
		// ends the stream before the limit, and the decoder then stands after that frame.
		row.end = d.walk.Position.Limit

		// The search can have gone past the limit.
		row.end.Stream, err = d.walk.Source.StreamAt(d.walk.Position.Limit.Offset, row.last.Place)
	default:
	}

	return err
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
	header, err := d.walk.NextHeader(ctx, d.walk.Position.Limit.Offset)
	if err == nil {
		row.count(header)
	}

	for err == nil && row.goesOn(header) && d.walk.Fits(header) {
		row.add(timeline.Frame{Place: d.walk.Source.Place(), Header: header})

		d.walk.Source.FoundFrame()
		d.walk.Source.Pass(1)

		header, err = d.walk.NextHeader(ctx, d.walk.Position.Limit.Offset)
	}

	// Without a header, no whole frame is left either.
	if errors.Is(err, source.ErrRead) {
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
	d.walk.Position.StandAfter(row.last.Header, row.step)

	err := d.walk.Next(ctx, d.walk.Position.Limit.Offset)
	if err != nil || d.walk.Block.HasFrame() {
		return err
	}

	row.end.Sample = d.walk.Position.Next

	row.marked = d.walk.Source.AfterMarker()

	// The decoder has stayed before a marker or a frame whose number goes down.
	return d.walk.Next(ctx, d.walk.Position.Limit.Offset)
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
	_, err := d.walk.Probe(ctx, d.walk.First(), d.walk.Position.Limit.Offset)

	// Foreign frames can have blocks of another size, so the numbers go on counting what they do here.
	step := d.walk.Position.Step
	row := d.begin(step)
	found := survey{
		stretches: []stretch{row}, origins: nil, within: d.walk.Position.Scope, traced: 0, compared: 0, crowded: false,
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

		err = d.bound(last, &row)
		if err != nil || d.walk.End() != nil {
			return found, err
		}

		over, err := d.ends(ctx, &found, &row)
		if err != nil || over {
			return found, err
		}

		if !found.add(&row) {
			break
		}
	}

	found.crowded = true

	return found, nil
}
