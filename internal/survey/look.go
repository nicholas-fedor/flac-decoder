// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// maxStarts is the most places where another stream starts that the search goes back from. It then goes through
// every header before the last of them, since a crafted file could have thousands.
const maxStarts = 4

// cross moves on to the frame after a place where the numbers go down, and tells whether that frame starts another
// stream.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - first: the first frame of the stream.
//   - low: the last frame before that place.
//
// Returns:
//   - timeline.Place: where that last frame ends, and the index of the first sample after it.
//   - bool: whether another stream starts for certain.
//   - error: a read or seek error, or the context's error.
func (e explorer) cross(ctx context.Context, first, low timeline.Frame) (timeline.Place, bool, error) {
	e.walk.MoveTo(low.Place)

	err := e.walk.Next(ctx, source.NoLimit)
	end := e.walk.Past()

	if err != nil {
		return end, false, err
	}

	err = e.walk.Next(ctx, source.NoLimit)

	// The walker stays before a frame whose number goes back. It takes one whose number goes up.
	if err != nil || e.walk.Block.HasFrame() {
		return end, false, err
	}

	end.Sample = e.walk.Position.Next

	err = e.walk.Next(ctx, source.NoLimit)

	if err != nil || e.walk.End() != nil {
		return end, e.walk.End() != nil, err
	}

	starts, err := e.starts(ctx, first, low, end.Sample)

	return end, starts, err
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
//   - timeline.Place: the end of the frame before the last place where the numbers go down.
//   - bool: whether the limit is the end of the stream. Otherwise only a look at every header can tell.
//   - error: a read or seek error, or the context's error.
func (e explorer) look(ctx context.Context, first timeline.Frame, last int64) (timeline.Place, bool, error) {
	var end timeline.Place

	// Each move to a frame forgets the waste of the failed frames before it, so the look needs a limit of its own.
	e.walk.Source.AllowWork()

	for range maxStarts {
		low, _, err := e.climb(ctx, first, span{first: first.Place, last: last, high: last + 1, density: 0})
		if errors.Is(err, errSpent) {
			return end, false, nil
		}

		if err != nil {
			return end, false, err
		}

		// The search can miss the last frame, since it passes over bytes after many damaged frames.
		if low.Offset == last {
			certain, failure := e.concludes(first, last)

			return end, certain, failure
		}

		var starts bool

		end, starts, err = e.cross(ctx, first, low)
		if err != nil || !starts {
			return end, false, err
		}

		e.walk.Position.Limit, last = end, low.Offset

		// No repeat comes before an end that the length in STREAMINFO confirms.
		if e.walk.Position.Complete() {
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
func (e explorer) concludes(first timeline.Frame, last int64) (bool, error) {
	if e.walk.Position.Total == 0 || e.walk.Position.Limit.Sample <= e.walk.Position.Total {
		return true, nil
	}

	joined, err := e.walk.Source.ProveJoined(first.Place, last)
	if err != nil || !joined {
		return false, err
	}

	e.walk.Position.Total = 0

	return true, nil
}
