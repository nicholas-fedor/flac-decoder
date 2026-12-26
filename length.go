// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// mark is a frame that the search for the end of a stream has reached.
type mark struct {
	place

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

// counted returns the place of the frame when its number counts something else.
//
// Parameters:
//   - step: the number of samples that one step of the number stands for.
//
// Returns:
//   - place: where the frame starts, and the index of its first sample.
func (m mark) counted(step int) place {
	return place{offset: m.offset, sample: m.header.FirstSample(step), stream: m.stream}
}

// follow finds the first whole frame between two offsets, unless its index or its number is not above that
// of a frame before it.
//
// The number can go down where the index does not, as in another stream with longer blocks that lacks its
// first frames.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - low: the frame before it.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - mark: the frame, or one after every other place when there is none.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (d *Decoder) follow(ctx context.Context, low mark, from, until int64) (mark, error) {
	if d.source.work.spent() {
		return low, errSpent
	}

	at, err := d.probe(ctx, from, until)
	if err != nil || at.offset == unknown {
		return mark{place: at, header: low.header}, err
	}

	found, err := d.recount(ctx)

	before := d.position

	before.last = low.header

	if found.sample <= low.sample || before.restarts(found.header) {
		found.place = place{offset: unknown, sample: unknown, stream: 0}
	}

	return found, err
}

// measure finds the end of the stream that the file starts with. The decoder then stands somewhere in that stream.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) measure(ctx context.Context) error {
	d.limit = place{offset: d.source.input.size, sample: unknown, stream: 0}

	if d.source.pages != nil {
		d.source.pages.Confine(d.first)
	}

	defer d.source.release()

	header := d.position.last

	// The next frames show what the coded numbers count, before any search relies on them.
	for met := 0; met < maxSettling && !d.position.settled; met++ {
		err := d.nextFrame(ctx, unknown)
		if err != nil {
			return err
		}
	}

	// A stream that ends first has no other frame that shows it. Those of the next one count something of their own.
	d.position.settled = d.position.settled || d.end != nil

	_, err := d.locate(ctx, unknown)
	if err != nil {
		return err
	}

	// A search has no use for what comes after the last frame.
	d.limit = d.past()

	// The marker of another stream can be all that damage has left of its start. It proves nothing when the length in
	// STREAMINFO ends at the last frame, or when the stream has no STREAMINFO to tell a copy by.
	if d.streamInfo.Channels > 0 && !d.confirmed(d.limit.sample) {
		d.source.markers = d.first
	}

	// The first frame alone did not show what its number counts, but the ones since then can have.
	first := mark{offset: d.first, sample: header.FirstSample(d.position.step), stream: 0, header: header}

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
	found := mark{place: d.here(), header: own.last}
	until := d.source.offset + max(minLead, leadFrames*d.size)

	next, at, err := d.source.headerAfter(0, until)
	if errors.Is(err, errMarker) {
		// The search goes on after a marker that starts no other stream.
		at = 0

		next, err = d.nextHeader(ctx, until)
	}

	for met := 1; err == nil; met++ {
		own.settle(next)

		found.sample = found.header.FirstSample(own.step)

		// Numbers more than a block apart show nothing, since a header is missing between them.
		if met == maxHeaders || next.Number-own.last.Number <= int64(own.last.BlockSize) {
			return found, nil
		}

		own.last = next

		next, at, err = d.source.headerAfter(at+1, until)
	}

	if errors.Is(err, errRead) || errors.Is(err, ctx.Err()) {
		return found, err
	}

	// The last frame of a stream has no header after it.
	return found, nil
}

// split finds the last frame before the index goes down between two offsets.
//
// Parameters:
//   - ctx: cancels the search.
//   - low: a frame of the stream.
//   - high: an offset from which every frame has a lower index or number than that one.
//
// Returns:
//   - mark: the last frame.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (d *Decoder) split(ctx context.Context, low mark, high int64) (mark, error) {
	for next := low.offset + 1; next < high; {
		at := next + (high-next)/half
		if high-next <= walkSize {
			at = next
		}

		found, err := d.follow(ctx, low, at, high)
		if err != nil {
			return low, err
		}

		if found.offset == unknown {
			high = at
		} else {
			low, next = found, d.current+d.size
		}
	}

	return low, nil
}
