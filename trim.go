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

// close moves the limit to the end of a stretch. The decoder then stands at the start of the audio.
//
// Parameters:
//   - ctx: cancels the search for the last whole frame.
//   - row: the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) close(ctx context.Context, row *stretch) error {
	var end place

	limit, before := d.limit, d.position

	err := d.enter(ctx, row, row.last.sample)

	for err == nil && d.end == nil {
		end.offset = d.past().offset

		err = d.nextFrame(ctx, row.until)
	}

	// The silence for damaged frames after the last whole one belongs to the stream.
	end.sample = d.position.next

	d.leave(limit, before)

	// The limit also counts the silence for damaged frames that start after it.
	if end.offset != limit.offset {
		d.limit = end
	}

	return err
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

	for at := 1; at < len(found.stretches); at++ {
		err = d.trace(ctx, &found, at)
		if err != nil {
			return found, err
		}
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
			return end, err == nil, err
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

// match compares the frames of a stretch with those that earlier ones have with the same numbers. Two origins become
// one when both have the same frames as the stretch.
//
// Beyond the limit on comparisons, it takes the stretch and those after it out of the survey.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - found: the survey.
//   - at: the index of the stretch.
//
// Returns:
//   - int: the index of the origin that has the same frames, or the number of origins when none has.
//   - map[int]bool: whether an origin has others in their place.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) match(ctx context.Context, found *survey, at int) (int, map[int]bool, error) {
	next := &found.stretches[at]
	differs, same := make(map[int]bool), len(found.origins)

	for before := range at {
		other := &found.stretches[before]

		switch {
		case differs[other.origin] || other.origin == same:
			continue
		case other.step != next.step:
			// Frames whose numbers count something else differ without a look at them.
			differs[other.origin] = true

			continue
		case !next.meets(other):
			continue
		case found.compared == maxComparisons:
			found.stretches, found.crowded = found.stretches[:at], true

			return same, differs, nil
		default:
		}

		found.compared++

		shown, err := d.compare(ctx, next, other)
		if err != nil {
			return same, nil, err
		}

		if shown == likenessSame {
			same = found.merge(same, other.origin)
		}

		differs[other.origin] = shown == likenessOther
	}

	return same, differs, nil
}

// trace finds the origin of a stretch, once it knows those of the stretches before it.
//
// The frames decide where another stretch has some with the same numbers. Otherwise the numbers and the bytes decide.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the survey.
//   - at: the index of the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trace(ctx context.Context, found *survey, at int) error {
	same, differs, err := d.match(ctx, found, at)
	if err != nil || at == len(found.stretches) {
		return err
	}

	if same == len(found.origins) {
		same = found.source(at)
	}

	// No other stream starts inside the pages of an Ogg stream.
	next := &found.stretches[at]

	next.foreign = differs[0] && !d.joined(found.stretches[at-1].last.offset, next.first.offset)

	found.assign(at, same)

	return nil
}

// trim moves the limit to the end of the stream that the file starts with. Until then it is after the last frame of the
// file. That frame can belong to another stream, or it can repeat an earlier one.
//
// In most files, a few frames show that the numbers go up to the end or that another stream starts. Where the numbers
// go down for another reason, it takes every header. When the stream then does not end at the length in STREAMINFO,
// that length is wrong or the stream is cut. The search starts again without it.
//
// Parameters:
//   - ctx: cancels the search for the end.
//   - first: the first frame of the stream.
//   - last: where the last frame of the file starts.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trim(ctx context.Context, first mark, last int64) error {
	limit := d.limit

	end, certain, err := d.look(ctx, first, last)
	if err != nil || certain {
		return err
	}

	// When the last frame of the file ends at the length in STREAMINFO, markers only count where all headers together
	// show whether one of them starts another stream.
	confirmed := d.confirmed(limit.sample)
	if confirmed {
		d.source.markers = d.first
	}

	found, err := d.inspect(ctx, end)

	if confirmed {
		d.source.markers = unknown
	}

	if err != nil {
		return err
	}

	if d.total > 0 && found.completed() == nil {
		d.total, d.limit = 0, limit

		return d.trim(ctx, first, last)
	}

	row := found.end()
	if row.end != d.limit {
		err = d.close(ctx, &row)
	}

	if err == nil {
		d.parts = found.parts(d.limit, d.position.step)
	}

	return err
}
