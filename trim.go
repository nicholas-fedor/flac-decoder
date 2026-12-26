// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "context"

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

	// A stretch that goes up to the limit can hold frames that are not told apart. Only the stretch knows its offset in
	// the FLAC stream.
	if row.end.offset != d.limit.offset || row.end.sample != d.limit.sample {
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

// inspect goes through every header up to the limit, and finds the origins of the frames. The decoder then stands at
// the start of the audio.
//
// Parameters:
//   - ctx: cancels the search for the headers and for the frames to compare.
//
// Returns:
//   - survey: what the headers show.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) inspect(ctx context.Context) (survey, error) {
	defer d.leave(d.limit, d.position)

	d.source.work.allow(d.source.input.size)

	found, err := d.stretches(ctx)
	if err == nil {
		err = d.traceRest(ctx, &found)
	}

	return found, err
}

// trim moves the limit to the end of the stream that the file starts with. Until then it is after the last frame of the
// file. That frame can belong to another stream, or it can repeat an earlier one.
//
// In most files, a few frames show that the numbers go up to the end or that another stream starts. Where they go down
// for another reason or past the length in STREAMINFO, it takes every header. When the stream does not end at that
// length, the length is wrong or unknown, or the stream is cut. It also takes every header when the few frames cost too
// much work.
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

	found, err := d.inspect(ctx)
	if err != nil {
		return err
	}

	if d.total == 0 {
		return d.separate(ctx, &found)
	}

	d.limit = found.latest(d.limit, end)

	found.cut(d.limit)

	if found.completed() != nil {
		return d.close(ctx, &found)
	}

	d.total = 0

	// The search starts again without that length when the headers do not tell all frames apart.
	if found.crowded {
		return d.trim(ctx, first, last)
	}

	return d.separate(ctx, &found)
}
