// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// walkSize is the number of bytes in which every frame is checked, at both ends of a part of the file and where a
// stream ends.
const walkSize = 32 << 10

// errSpent means that the searches have come to the limit of their work.
var errSpent = errors.New("too much work")

// follow finds the first whole frame between two offsets, unless the numbers go down there.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - low: the frame before it.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - timeline.Frame: the frame, or one after every other place when there is none.
//   - bool: whether the numbers go down there, or the stream ends before the last of those offsets.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (d *Decoder) follow(ctx context.Context, low timeline.Frame, from, until int64) (timeline.Frame, bool, error) {
	if d.walk.Source.Work.Spent() {
		return low, false, errSpent
	}

	at, err := d.walk.Probe(ctx, from, until)
	if err != nil || at.Offset == timeline.Unknown {
		// A frame of another format ends the stream too.
		return timeline.Frame{Place: at, Header: low.Header}, d.walk.Size() > 0 || !d.walk.Source.Exhausted(until), err
	}

	found, err := d.walk.Recount(ctx)

	falls := d.falls(low, found)
	if falls {
		found.Place = timeline.Nowhere()
	}

	return found, falls, err
}

// falls reports whether the index or the number of a frame is not above that of a frame before it.
//
// The number can go down where the index does not, as in another stream with longer blocks that lacks its
// first frames.
//
// Parameters:
//   - low: the frame before.
//   - found: the frame.
//
// Returns:
//   - bool: whether one of them is not.
func (d *Decoder) falls(low, found timeline.Frame) bool {
	return found.Sample <= low.Sample || d.walk.Position.Step.Restarts(low.Header, found.Header)
}

// measure finds the end of the stream that the file starts with, and goes back to its start. Every later search keeps
// to what it finds.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) measure(ctx context.Context) error {
	header := d.walk.Position.Last

	err := d.walk.FindLast(ctx)
	if err != nil {
		return err
	}

	// The marker of another stream can be all that damage has left of its start. It proves nothing when the length in
	// STREAMINFO ends at the last frame, or when the stream has no STREAMINFO to tell a copy by.
	if d.walk.Described() && !d.walk.Position.Complete() {
		d.walk.Source.StopAtMarkers(d.walk.First())
	}

	// The first frame alone did not show what its number counts, but the ones since then can have.
	first := timeline.Frame{
		Offset: d.walk.First(), Sample: header.FirstSample(int(d.walk.Position.Step)), Stream: 0,
		Header: header,
	}

	found, err := d.trim(ctx, first, d.walk.Current())
	if err != nil {
		return err
	}

	d.walk.Source.Release()

	err = d.walk.Rewind(ctx)
	if err != nil {
		return err
	}

	// Another stream can change both while it plays. A seek goes back to what they are now.
	d.walk.Position.Keep()

	d.walk.Parts = found.parts(d.walk.Position.Scope)

	return nil
}
