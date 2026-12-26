// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
)

// Limits of the first look for the end of a stream.
const (
	// stride divides the distance to the nearer end of a part of the file to give how much further the next
	// frame to check is.
	stride = 4
	// maxStarts is the most places where another stream starts that the search goes back from. It then goes through
	// every header before the last of them, since a crafted file could have thousands.
	maxStarts = 4
)

// climb finds the last frame before the numbers go down in a part of the file.
//
// Parameters:
//   - ctx: cancels the search.
//   - low: the first frame of the part.
//   - last: where the last frame of the part starts.
//
// Returns:
//   - mark: the frame. It is the last one of the part when the numbers only go up.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (d *Decoder) climb(ctx context.Context, low mark, last int64) (mark, error) {
	first := low.offset

	for at := first + 1; low.offset < last; at = d.further(first, last) {
		found, err := d.follow(ctx, low, at, last+1)
		if err != nil {
			return low, err
		}

		if found.offset == unknown {
			return d.split(ctx, low, at)
		}

		low = found
	}

	return low, nil
}

// cross moves on to the frame after a place where the numbers go down, and tells whether that frame starts another
// stream.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - first: the first frame of the stream.
//   - low: the last frame before that place.
//
// Returns:
//   - place: where that last frame ends, and the index of the first sample after it.
//   - bool: whether another stream starts for certain.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) cross(ctx context.Context, first, low mark) (place, bool, error) {
	d.moveTo(low.place)

	err := d.nextFrame(ctx, unknown)
	end := d.past()

	if err != nil {
		return end, false, err
	}

	err = d.nextFrame(ctx, unknown)

	// The decoder stays before a frame whose number goes back. It takes one whose number goes up.
	if err != nil || len(d.block.channels) > 0 {
		return end, false, err
	}

	end.sample = d.position.next

	err = d.nextFrame(ctx, unknown)

	if err != nil || d.end != nil {
		return end, d.end != nil, err
	}

	starts, err := d.starts(ctx, first, low, end.sample)

	return end, starts, err
}

// further returns where to look for the next frame to check in a part of the file.
//
// It is ahead of the frame decoded last by a quarter of the distance to the nearer end of the part. Within 32 KiB of
// either end, it is right after that frame. A repeat at the end of the part goes back over more frames than come after
// that place, so no step passes over it. When the length in STREAMINFO ends with the file, there is no such repeat, and
// the steps grow up to the last frame.
//
// Parameters:
//   - first: where the first frame of the part starts.
//   - last: where the last one starts.
//
// Returns:
//   - int64: the offset in the file.
func (d *Decoder) further(first, last int64) int64 {
	near := d.current - first
	if !d.confirmed(d.limit.sample) {
		near = min(near, last-d.current)
	}

	next := d.current + d.size
	if near <= walkSize {
		return next
	}

	return max(next, min(d.current+near/stride, last-d.largest))
}

// look looks at a few frames for the end of the stream.
//
// It moves the limit back to each place where another stream starts for certain. It also drops the length in STREAMINFO
// when the pages of an Ogg file show that it is too low.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - first: the first frame of the stream.
//   - last: where the last frame of the file starts.
//
// Returns:
//   - place: the end of the frame before the last place where the numbers go down.
//   - bool: whether the limit is the end of the stream. Otherwise only a look at every header can tell.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) look(ctx context.Context, first mark, last int64) (place, bool, error) {
	var end place

	// Each move to a frame forgets the waste of the failed frames before it, so the look needs a limit of its own.
	d.source.work.allow(d.source.input.size)

	for range maxStarts {
		low, err := d.climb(ctx, first, last)
		if errors.Is(err, errSpent) {
			return end, false, nil
		}

		if err != nil {
			return end, false, err
		}

		if low.offset == last {
			certain, failure := d.concludes(first, last)

			return end, certain, failure
		}

		var starts bool

		end, starts, err = d.cross(ctx, first, low)
		if err != nil || !starts {
			return end, false, err
		}

		d.limit, last = end, low.offset

		// No repeat comes before an end that the length in STREAMINFO confirms.
		if d.confirmed(end.sample) {
			return end, true, nil
		}
	}

	return end, false, nil
}

// concludes reports whether the limit is the end of the stream, when the numbers go up to the last frame before it.
//
// It is, unless the numbers also go past the length in STREAMINFO. Those frames are then none of the stream's, or that
// length is wrong. It is wrong when all pages of an Ogg file up to the last frame belong to one stream, and this then
// drops it. The search has jumped over most of the pages, so this reads them first.
//
// Parameters:
//   - first: the first frame of the stream.
//   - last: where the last frame before the limit starts.
//
// Returns:
//   - bool: whether it is. Otherwise only a look at every header can tell.
//   - error: a read or seek error.
func (d *Decoder) concludes(first mark, last int64) (bool, error) {
	if d.total == 0 || d.limit.sample <= d.total {
		return true, nil
	}

	// More pages can only show that the two frames are not of one stream.
	if !d.joined(first.offset, last) {
		return false, nil
	}

	_, err := d.source.streamAt(last, first.place)
	if err != nil || !d.joined(first.offset, last) {
		return false, err
	}

	d.total = 0

	return true, nil
}
