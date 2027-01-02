// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// maxBreaks is the most places passed where a number does not go on from the one before. One or two frames are
// decoded at each.
const maxBreaks = 4096

// begin returns the stretch that starts with the frame decoded last.
//
// Parameters:
//   - step: what its number counts, unless the frame after it shows something else.
//
// Returns:
//   - stretch: a stretch of that frame alone. When the stream has ended, it only starts at the limit.
func (e explorer) begin(step timeline.Numbering) stretch {
	var next stretch

	next.first.Place = e.walk.Position.Limit

	if e.walk.End() == nil {
		next.step = step

		next.add(e.walk.Frame())

		next.first, next.end.Offset, next.end.Stream = next.last, e.walk.Past().Offset, e.walk.Past().Stream
	}

	return next
}

// bound sets where a stretch ends, once the walker has looked for the next one.
//
// Parameters:
//   - row: the stretch.
//   - next: the one after it, which only starts at the limit when the stream has ended.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (e explorer) bound(row, next *stretch) error {
	var err error

	row.until = next.first.Offset

	switch {
	case e.walk.End() == nil:
		// Only a decode of the last frame would show where it ends.
		row.end.Offset = min(row.last.Offset+row.size(), row.until)
		row.end.Stream = min(row.last.Stream+row.size(), next.first.Stream)
	case !e.walk.ChangedFormat() && e.walk.Position.Complete():
		// The silence for damaged frames can take the stream to the length in STREAMINFO. A frame of another format
		// ends the stream before the limit.
		row.end = e.walk.Position.Limit

		// The search can have gone past the limit.
		row.end.Stream, err = e.walk.Source.StreamAt(e.walk.Position.Limit.Offset, row.last.Place)
	default:
	}

	return err
}

// extend adds the frames to a stretch whose headers go on from it.
//
// Parameters:
//   - ctx: cancels the search for the headers.
//   - row: the stretch. The walker stands after its last frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (e explorer) extend(ctx context.Context, row *stretch) error {
	header, err := e.walk.NextHeader(ctx, e.walk.Position.Limit.Offset)
	if err == nil {
		row.count(header)
	}

	for err == nil && row.goesOn(header) && e.walk.Fits(header) {
		row.add(timeline.Frame{Place: e.walk.Source.Place(), Header: header})

		e.walk.Source.FoundFrame()
		e.walk.Source.Pass(1)

		header, err = e.walk.NextHeader(ctx, e.walk.Position.Limit.Offset)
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
func (e explorer) proceed(ctx context.Context, row *stretch) error {
	e.walk.Position.StandAfter(row.last.Header, row.step)

	err := e.walk.Next(ctx, e.walk.Position.Limit.Offset)
	if err != nil || e.walk.Block.HasFrame() {
		return err
	}

	row.end.Sample = e.walk.Position.Next

	row.marked = e.walk.Source.AfterMarker()

	// The walker has stayed before a marker or a frame whose number goes down.
	return e.walk.Next(ctx, e.walk.Position.Limit.Offset)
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
func (e explorer) stretches(ctx context.Context) (survey, error) {
	_, err := e.walk.Probe(ctx, e.walk.First(), e.walk.Position.Limit.Offset)

	// Foreign frames can have blocks of another size, so the numbers go on counting what they do here.
	step := e.walk.Position.Step
	row := e.begin(step)
	found := survey{
		stretches: []stretch{row}, origins: nil, within: e.walk.Position.Scope, traced: 0, compared: 0, crowded: false,
	}

	if err != nil {
		return found, err
	}

	for range maxBreaks {
		last := &found.stretches[len(found.stretches)-1]

		err = e.extend(ctx, last)
		if err != nil {
			return found, err
		}

		err = e.proceed(ctx, last)
		if err != nil {
			return found, err
		}

		row = e.begin(step)

		err = e.bound(last, &row)
		if err != nil || e.walk.End() != nil {
			return found, err
		}

		over, err := e.ends(ctx, &found, &row)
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
