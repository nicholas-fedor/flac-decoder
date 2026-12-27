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

// mark is a frame that the search for the end of a stream has reached.
type mark struct {
	timeline.Place

	// header is the frame's header.
	header frame.Header
}

// Limits of the frames that are checked to find the length.
const (
	// maxSettling is the most frames after the first one that are decoded to find out what the coded
	// numbers count. With no frame missing, two always show it.
	maxSettling = 2
	// walkSize is the number of bytes in which every frame is checked, at both ends of a part of the file and
	// where a stream ends.
	walkSize = 32 << 10
	// maxHeaders is the most headers after a frame that are read to find out what its number counts. Without
	// a limit, a crafted file could make the check read thousands of headers for each frame.
	maxHeaders = 8
)

// errSpent means that the searches have come to the limit of their work.
var errSpent = errors.New("too much work")

// counted returns the place of the frame when its number counts something else.
//
// Parameters:
//   - step: what the number counts.
//
// Returns:
//   - timeline.Place: where the frame starts, and the index of its first sample.
func (m mark) counted(step timeline.Numbering) timeline.Place {
	return timeline.Place{Offset: m.Offset, Sample: m.header.FirstSample(int(step)), Stream: m.Stream}
}

// follow finds the first whole frame between two offsets, unless the numbers go down there.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - low: the frame before it.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - mark: the frame, or one after every other place when there is none.
//   - bool: whether the numbers go down there, or the stream ends before the last of those offsets.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (d *Decoder) follow(ctx context.Context, low mark, from, until int64) (mark, bool, error) {
	if d.source.Work.Spent() {
		return low, false, errSpent
	}

	at, err := d.probe(ctx, from, until)
	if err != nil || at.Offset == timeline.Unknown {
		// A frame of another format ends the stream too.
		return mark{Place: at, header: low.header}, d.size > 0 || !d.source.Exhausted(until), err
	}

	found, err := d.recount(ctx)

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
func (d *Decoder) falls(low, found mark) bool {
	return found.Sample <= low.Sample || d.position.Step.Restarts(low.header, found.header)
}

// measure finds the end of the stream that the file starts with. The decoder then stands somewhere in that stream.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//
// Returns:
//   - survey: what every header shows, or an empty survey when nothing needed them all.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) measure(ctx context.Context) (survey, error) {
	var none survey

	d.position.Limit = timeline.Place{Offset: d.source.Size(), Sample: timeline.Unknown, Stream: 0}

	d.source.Confine(d.first)

	defer d.source.Release()

	header := d.position.Last

	// The next frames show what the coded numbers count, before any search relies on them.
	for met := 0; met < maxSettling && !d.position.Settled; met++ {
		err := d.nextFrame(ctx, source.NoLimit)
		if err != nil {
			return none, err
		}
	}

	// A stream that ends first has no other frame that shows it. Those of the next one count something of their own.
	d.position.Settled = d.position.Settled || d.end != nil

	_, err := d.locate(ctx, timeline.Unknown)
	if err != nil {
		return none, err
	}

	// A search has no use for what comes after the last frame.
	d.position.Limit = d.past()

	// The marker of another stream can be all that damage has left of its start. It proves nothing when the length in
	// STREAMINFO ends at the last frame, or when the stream has no STREAMINFO to tell a copy by.
	if d.streamInfo.Channels > 0 && !d.position.Complete() {
		d.source.StopAtMarkers(d.first)
	}

	// The first frame alone did not show what its number counts, but the ones since then can have.
	first := mark{Offset: d.first, Sample: header.FirstSample(int(d.position.Step)), Stream: 0, header: header}

	return d.trim(ctx, first, d.current)
}

// recount returns the frame decoded last, with the index of its first sample.
//
// The bytes after the frame mostly stay unused, so the next search needs no move in the file. Only a marker or a page
// before the next header makes this use them.
//
// The frame can be one of another stream, whose numbers count something else. Two headers in a row show what
// they count. The first one is the frame's own, unless the header after it is damaged.
//
// Parameters:
//   - ctx: cancels the search for the headers.
//
// Returns:
//   - mark: the frame.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) recount(ctx context.Context) (mark, error) {
	own := d.position
	found := mark{Place: d.here(), header: own.Last}
	until := d.source.Place().Offset + timeline.Reach(d.size)

	next, at, err := d.source.HeaderAfter(0, until)
	if errors.Is(err, source.ErrMarker) {
		// The search goes on after a marker that starts no other stream.
		at = 0

		next, err = d.nextHeader(ctx, until)
	}

	for met := 1; err == nil; met++ {
		inRow := own.Settle(next)

		found.Place = found.counted(own.Step)

		if met == maxHeaders || inRow {
			return found, nil
		}

		own.Last = next

		next, at, err = d.source.HeaderAfter(at+1, until)
	}

	if errors.Is(err, source.ErrRead) || errors.Is(err, ctx.Err()) {
		return found, err
	}

	// The last frame of a stream has no header after it.
	return found, nil
}
