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

// close moves the limit to the end of the stream that a survey shows, and keeps the parts of the file up to there. The
// decoder then stands at the start of the audio.
//
// Parameters:
//   - ctx: cancels the search for the last whole frame.
//   - found: the survey.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) close(ctx context.Context, found *survey) error {
	row := found.end()

	// A stretch that goes up to the limit can hold frames that are not told apart.
	if row.end != d.limit {
		var end place

		limit, before := d.limit, d.position

		err := d.enter(ctx, &row, row.last.sample)

		for err == nil && d.end == nil {
			end.offset = d.past().offset

			err = d.nextFrame(ctx, row.until)
		}

		// The silence for damaged frames after the last whole one belongs to the stream.
		end.sample = d.position.next

		d.leave(limit, before)

		if err != nil {
			return err
		}

		// The limit also counts the silence for damaged frames that start after it.
		if end.offset != limit.offset {
			d.limit = end
		}
	}

	d.parts = found.parts(d.limit, d.position.step)

	return nil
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

	next := mark{place: d.here(), header: d.position.last}

	switch {
	case err != nil || d.end != nil:
		return end, d.end != nil, err
	case d.confirmed(end.sample) && d.divides(low, next):
		// Frames that end at that length are foreign when the stream goes on with one that it still lacks.
		held, err := d.holds(ctx, first, low, next)

		return end, held, err
	default:
		return end, d.total == 0 && d.renews(low, next), nil
	}
}

// inspect goes through every header up to the limit. The decoder then stands at the start of the audio.
//
// Parameters:
//   - ctx: cancels the search for the headers and for the frames to compare.
//   - end: where the stream seems to end. The limit moves there when it is at the length in STREAMINFO and the frames
//     before it are not all told apart.
//
// Returns:
//   - survey: what the headers show.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) inspect(ctx context.Context, end place) (survey, error) {
	limit, before := d.limit, d.position

	defer func() { d.leave(limit, before) }()

	found, err := d.stretches(ctx)
	if err != nil {
		return found, err
	}

	err = d.traceRest(ctx, &found)
	if err != nil {
		return found, err
	}

	if found.crowded {
		// The first look can have found the end among the frames that are not told apart.
		if found.hides(end.offset) && d.confirmed(end.sample) {
			limit = end
		}

		found.cut(limit)
	}

	return found, nil
}

// look looks at a few frames for the end of the stream. It moves the limit back to each place where another stream
// starts for certain.
// It also drops the length in STREAMINFO when the pages of an Ogg file show that it is too low.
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

	for range maxStarts {
		low, err := d.climb(ctx, first, last)
		if err != nil || low.offset == last {
			// Frames after the length in STREAMINFO are none of the stream's, or that length is wrong. The pages of an
			// Ogg file show the second.
			if d.limit.sample > d.total && d.joined(first.offset, last) {
				d.total = 0
			}

			return end, d.total == 0 || d.limit.sample <= d.total, err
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

// trim moves the limit to the end of the stream that the file starts with. Until then it is after the last frame of the
// file. That frame can belong to another stream, or it can repeat an earlier one.
//
// In most files, a few frames show that the numbers go up to the end or that another stream starts. Where they go down
// for another reason or past the length in STREAMINFO, it takes every header. When the stream does not end at that
// length, the length is wrong or the stream is cut.
//
// Parameters:
//   - ctx: cancels the search for the end.
//   - first: the first frame of the stream.
//   - last: where the last frame of the file starts.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trim(ctx context.Context, first mark, last int64) error {
	end, certain, err := d.look(ctx, first, last)
	if err != nil || certain || d.limit.offset <= first.offset {
		// The first frame can go on in a page of another stream, which the search leaves out. No frame is left then.
		return err
	}

	// All headers together show whether a marker starts another stream. A few of them do not when the file ends at
	// the length in STREAMINFO.
	if d.total > 0 {
		d.source.markers = d.first
	}

	found, err := d.inspect(ctx, end)
	if err != nil {
		return err
	}

	if d.total == 0 || found.completed() != nil {
		return d.close(ctx, &found)
	}

	d.total = 0

	// The search starts again without that length when the headers do not tell all frames apart.
	if found.crowded {
		return d.trim(ctx, first, last)
	}

	err = d.separate(ctx, &found)
	if err != nil {
		return err
	}

	d.surveyed = true

	return d.close(ctx, &found)
}
