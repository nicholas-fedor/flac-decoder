// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// close moves the limit to the end of the stream that a survey shows. The decoder then stands at the start of the
// audio.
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
	if row.end.Offset != d.walk.Position.Limit.Offset || row.end.Sample != d.walk.Position.Limit.Sample {
		var end timeline.Place

		before := d.walk.Position

		err := d.walk.Enter(ctx, row.scope(&d.walk.Position.Scope), row.last.Sample)

		for err == nil && d.walk.End() == nil {
			end.Offset = d.walk.Past().Offset

			err = d.walk.Next(ctx, row.until)
		}

		// The silence for damaged frames after the last whole one belongs to the stream.
		end.Sample = d.walk.Position.Next

		d.walk.Leave(before)

		if err != nil {
			return err
		}

		// The limit also counts the silence for damaged frames that start after it.
		if end.Offset != before.Limit.Offset {
			d.walk.Position.Limit, found.within.Limit = end, end
		}
	}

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
	defer d.walk.Leave(d.walk.Position)

	d.walk.Source.AllowWork()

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
//   - survey: what every header shows, or an empty survey when nothing needed them all.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trim(ctx context.Context, first timeline.Frame, last int64) (survey, error) {
	var found survey

	end, certain, err := d.look(ctx, first, last)
	if err != nil || certain || d.walk.Position.Limit.Offset <= first.Offset {
		// The first frame can go on in a page of another stream, which the search leaves out. No frame is left then.
		return found, err
	}

	// All headers together show whether a marker starts another stream. A few of them do not when the file ends at
	// the length in STREAMINFO.
	if d.walk.Position.Total > 0 {
		d.walk.Source.StopAtMarkers(d.walk.First())
	}

	found, err = d.inspect(ctx)
	if err != nil {
		return found, err
	}

	if d.walk.Position.Total > 0 {
		found.within.Limit = found.latest(end)
		d.walk.Position.Limit = found.within.Limit

		found.cut()

		if found.completed() != nil {
			err = d.close(ctx, &found)

			return found, err
		}

		d.walk.Position.Total = 0

		// The search starts again without that length when the headers do not tell all frames apart.
		if found.crowded {
			return d.trim(ctx, first, last)
		}
	}

	err = d.separate(ctx, &found)

	return found, err
}
