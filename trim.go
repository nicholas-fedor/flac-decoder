// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "context"

// Limits of the search for the end of a stream.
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
//   - error: a read or seek error, or the context's error.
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

// close moves the limit to the end of a stretch.
//
// Parameters:
//   - ctx: cancels the search for the last whole frame.
//   - row: the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) close(ctx context.Context, row *stretch) error {
	var end place

	err := d.enter(ctx, row, row.last.sample)

	for err == nil && d.end == nil {
		end.offset = d.past().offset

		err = d.nextFrame(ctx, row.until)
	}

	// The silence for damaged frames after the last whole one belongs to the stream.
	end.sample = d.position.next
	d.limit = end

	return err
}

// cross moves on to the frame after a place where the numbers go down, and tells whether that frame starts another
// stream.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - low: the last frame before that place.
//
// Returns:
//   - place: where that last frame ends, and the index of the first sample after it.
//   - bool: whether another stream starts for certain.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) cross(ctx context.Context, low mark) (place, bool, error) {
	d.moveTo(low.place)

	err := d.nextFrame(ctx, unknown)
	end := d.past()

	if err != nil {
		return end, false, err
	}

	err = d.nextFrame(ctx, unknown)
	end.sample = d.position.next

	// The decoder stays before a frame whose number goes back. It takes one whose number goes up.
	if err != nil || len(d.block.channels) > 0 {
		return end, false, err
	}

	err = d.nextFrame(ctx, unknown)

	return end, d.end != nil || d.starts(low, end.sample), err
}

// inspect goes through every header up to the limit, and moves the limit to the end of the stream.
//
// Parameters:
//   - ctx: cancels the search for the headers and for the frames to compare.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) inspect(ctx context.Context) error {
	audio, limit, before := d.audio, d.limit, d.position

	defer func() { d.audio, d.position = audio, before }()

	rows, err := d.stretches(ctx)
	if err != nil {
		return err
	}

	found := survey{stretches: rows, origins: []origin{{since: 0, first: 0, top: 0, foreign: false}}}

	for at := 1; at < len(rows); at++ {
		err = d.trace(ctx, &found, at)
		if err != nil {
			return err
		}
	}

	last := found.end(d.streamInfo.Samples)
	if last.end != limit {
		err = d.close(ctx, &last)
	}

	// The limit also counts the silence for damaged frames that start after it.
	if last.end == limit || d.limit.offset == limit.offset {
		d.limit = limit
	}

	return err
}

// trace finds the origin of a stretch, once it knows those of the stretches before it.
//
// The frames decide where another stretch has some with the same numbers. Two origins are one when both have the same
// frames as the stretch. Otherwise the numbers and the bytes decide.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the survey.
//   - at: the index of the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trace(ctx context.Context, found *survey, at int) error {
	next := &found.stretches[at]
	fresh := len(found.origins)
	differs, same := make(map[int]bool, fresh), fresh

	for before := range at {
		other := &found.stretches[before]
		if differs[other.origin] || other.origin == same {
			continue
		}

		shown, err := d.compare(ctx, next, other)
		if err != nil {
			return err
		}

		if shown == likenessSame {
			same = found.merge(same, other.origin)
		}

		differs[other.origin] = shown == likenessOther
	}

	if same == fresh {
		same = found.source(at)
	}

	// No other stream starts inside the pages of an Ogg stream.
	next.foreign = differs[0] && !d.joined(found.stretches[at-1].last.offset, next.first.offset)

	found.assign(at, same)

	return nil
}

// trim moves the limit to the end of the stream that the file starts with. Until then it is after the last frame of the
// file. That frame can belong to another stream, or it can repeat an earlier one.
//
// In most files, a few frames show that the numbers go up to the end or that another stream starts. Where the numbers
// go down for another reason, it takes every header.
//
// Parameters:
//   - ctx: cancels the search for the end.
//   - first: the first frame of the stream.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trim(ctx context.Context, first mark) error {
	last := d.current

	for range maxStarts {
		low, err := d.climb(ctx, first, last)
		if err != nil || low.offset == last {
			return err
		}

		end, starts, err := d.cross(ctx, low)
		if err != nil {
			return err
		}

		if !starts {
			break
		}

		d.limit, last = end, low.offset

		// No repeat comes before an end that the length in STREAMINFO confirms.
		if d.confirmed(end.sample) {
			return nil
		}
	}

	return d.inspect(ctx)
}
