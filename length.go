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
	// walkSize is the number of bytes in which every frame is checked, at the start of the audio and where
	// a stream ends.
	walkSize = 32 << 10
	// stride divides the distance from the first frame to give how much further the next frame to check is.
	stride = 4
	// maxRepeats is the most places where a stream repeats frames that the check goes on from. In a stream
	// with more, the numbers are no guide. Without a limit, numbers that go down at every frame would make
	// the check decode each frame many times.
	maxRepeats = 8
	// maxHeaders is the most headers after a frame that are read to find out what its number counts. Without
	// a limit, a crafted file could make the check read thousands of headers for each frame.
	maxHeaders = 8
)

// cross finds the frame between two offsets where the index goes down, and moves the limit there when that
// frame starts another stream.
//
// Parameters:
//   - ctx: cancels the search.
//   - low: a frame of the stream.
//   - high: an offset from which every frame has a lower index or number than that one.
//
// Returns:
//   - mark: the frame that the stream goes on with, or one after every other place when it ends.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) cross(ctx context.Context, low mark, high int64) (mark, error) {
	low, err := d.split(ctx, low, high)
	if err != nil {
		return low, err
	}

	d.moveTo(low.place)

	err = d.nextFrame(ctx, unknown)
	if err != nil {
		return low, err
	}

	last := d.position.last.Number
	limit := place{offset: d.current + d.size, sample: unknown}

	err = d.nextFrame(ctx, unknown)
	limit.sample = d.position.next

	// The decoder stays before a frame whose index goes back.
	back := len(d.block.channels) == 0
	if err == nil && back {
		err = d.nextFrame(ctx, unknown)
	}

	if err != nil {
		return low, err
	}

	if d.end != nil || back && d.starts(limit, last) {
		d.limit = limit

		low.place = place{offset: unknown, sample: unknown}

		return low, nil //nolint:nilerr // The end of the stream is no failure.
	}

	return d.recount(ctx)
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
//   - error: a read or seek error, or the context's error.
func (d *Decoder) follow(ctx context.Context, low mark, from, until int64) (mark, error) {
	at, err := d.probe(ctx, from, until)
	if err != nil || at.offset == unknown {
		return mark{place: at, header: low.header}, err
	}

	found, err := d.recount(ctx)

	before := d.position

	before.last = low.header

	if found.sample <= low.sample || before.restarts(found.header) {
		found.place = place{offset: unknown, sample: unknown}
	}

	return found, err
}

// measure finds the end of the stream that the file starts with. The decoder then stands somewhere in that stream.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//   - size: the size of the file in bytes.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) measure(ctx context.Context, size int64) error {
	d.limit = place{offset: size, sample: unknown}

	if d.source.pages != nil {
		d.source.pages.Confine(d.first)

		defer d.source.pages.Release()
	}

	first := mark{offset: d.first, sample: d.audio.sample, header: d.position.last}

	// The next frames show what the coded numbers count, before any search relies on them.
	for met := 0; met < maxSettling && !d.position.settled; met++ {
		err := d.nextFrame(ctx, unknown)
		if err != nil {
			return err
		}
	}

	// A stream that ends first has no other frame that shows it. Those of the next one count something of their own.
	d.position.settled = d.position.settled || d.end != nil

	err := d.locate(ctx, unknown)
	if err != nil {
		return err
	}

	// A search has no use for what comes after the last frame.
	d.limit = place{offset: d.current + d.size, sample: d.position.next}

	return d.trim(ctx, first)
}

// recount returns the frame decoded last, with the index of its first sample.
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

	for range maxHeaders {
		next, err := d.nextHeader(ctx, until)

		switch {
		case err == nil:
			own.settle(next)
		case errors.Is(err, errRead), errors.Is(err, ctx.Err()):
			return found, err
		default:
			// The last frame of a stream has no header after it.
			return found, nil
		}

		found.sample = found.header.FirstSample(own.step)

		// Numbers more than a block apart show nothing, since a header is missing between them.
		if next.Number-own.last.Number <= int64(own.last.BlockSize) {
			break
		}

		own.last = next

		d.source.pass(1)
	}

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
//   - error: a read or seek error, or the context's error.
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

// starts reports whether the frame decoded last starts another stream. A stream can also repeat some of
// its frames, and its numbers then go back too.
//
// STREAMINFO tells the two apart when its length ends either here or at the last frame of the file.
// Otherwise only the number 0 starts another stream. In an Ogg file, another stream starts with a page of its own.
// Numbers that go back among the pages of the same stream are always a repeat.
//
// Parameters:
//   - end: where the frames before it end, and the index of the first sample after them.
//   - last: the number of the frame before it.
//
// Returns:
//   - bool: whether it does.
func (d *Decoder) starts(end place, last int64) bool {
	if d.source.pages != nil && d.source.pages.Joins(end.offset-1, d.current) {
		return false
	}

	switch d.streamInfo.Samples {
	case end.sample:
		return true
	case d.limit.sample:
		return false
	default:
		return d.position.last.Number == 0 && last > 0
	}
}

// trim moves the limit to the end of the stream that the file starts with when another one follows it.
//
// At first it checks every frame in turn. Each frame that it checks after that is a quarter further from the
// first one than the frame before it, and the last frame comes last. One of them then has a lower index in
// the other stream, unless that one takes less than a quarter of the bytes for a sample. The limit stays
// where it is when the stream repeats frames in more than 8 places.
//
// Parameters:
//   - ctx: cancels the search for the end.
//   - low: the first frame of the stream.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trim(ctx context.Context, low mark) error {
	last := d.current

	for at, repeats := low.offset+1, 0; low.offset < last && repeats <= maxRepeats; {
		found, err := d.follow(ctx, low, at, last+1)
		if err == nil && found.offset == unknown {
			found, err = d.cross(ctx, low, at)
			repeats++
		}

		if err != nil || found.offset == unknown {
			return err
		}

		low, at = found, d.current+d.size

		if passed := low.offset - d.first; passed > walkSize {
			at = max(at, min(low.offset+passed/stride, last-d.largest))
		}
	}

	return nil
}
