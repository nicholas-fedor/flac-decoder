// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// begins reports whether another stream starts with a frame that has the number 0 again.
//
// One of the first eight frames has to differ from that of the first stream. Otherwise that stream can have started
// again, as where a download broke off. Only frames that start within 32 KiB count, since those further on can be those
// of a third stream.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - stream: the first stretch of the first stream.
//   - next: the frame.
//
// Returns:
//   - bool: whether one does for certain.
//   - error: a read or seek error, or the context's error.
func (e explorer) begins(ctx context.Context, stream *stretch, next timeline.Frame) (bool, error) {
	defer e.walk.Leave(e.walk.Position)

	// Nothing shows yet how far its numbers go on.
	limit := e.walk.Position.Limit

	limit.Offset = min(next.Offset+walkSize, limit.Offset)

	rest := e.walk.Position.Within(next.Place, limit, stream.step)

	imprints, err := e.recordFirst(ctx, stream)
	if err != nil {
		return false, err
	}

	shown, err := e.resemble(ctx, rest, imprints)

	return shown == likenessOther, err
}

// divides reports whether another stream can start with a frame.
//
// None does before the end that [Measure] has found, nor where the pages of an Ogg file show that the stream goes on.
//
// Parameters:
//   - low: the frame before it.
//   - next: the frame.
//
// Returns:
//   - bool: whether one can.
func (e explorer) divides(low, next timeline.Frame) bool {
	return !e.walk.Position.Final() && !e.walk.Source.Joins(low.Offset, next.Offset)
}

// holds reports whether the stream has already had a frame that comes where the numbers go down.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - stream: the frames before that place.
//   - next: the frame after it.
//
// Returns:
//   - bool: whether a whole frame before that place has the same index. It is also true when the stream needs none
//     there to reach the length in STREAMINFO.
//   - error: a read or seek error, or the context's error.
func (e explorer) holds(ctx context.Context, stream *stretch, next timeline.Frame) (bool, error) {
	if !e.walk.Position.Needs(stream.first.Place, next.Sample) {
		return true, nil
	}

	defer e.walk.Leave(e.walk.Position)

	err := e.walk.Enter(ctx, stream.scope(&e.walk.Position.Scope), next.Sample)
	if err != nil {
		return false, err
	}

	return e.walk.Reach(ctx, next.Sample)
}

// renews reports whether another stream can start with a frame because its number is 0 again. The first stream can also
// start again there. While STREAMINFO has a length, that length decides instead.
//
// Parameters:
//   - low: the frame before it.
//   - next: the frame.
//
// Returns:
//   - bool: whether one can.
func (e explorer) renews(low, next timeline.Frame) bool {
	return e.walk.Position.Total == 0 && next.Header.Number == 0 && low.Header.Number > 0 && e.divides(low, next)
}

// starts reports whether the frame decoded last starts another stream.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - first: the first frame of the first stream.
//   - low: the frame before the one decoded last.
//   - end: the index of the first sample after that one.
//
// Returns:
//   - bool: whether it does for certain.
//   - error: a read or seek error, or the context's error.
func (e explorer) starts(ctx context.Context, first, low timeline.Frame, end int64) (bool, error) {
	next := e.walk.Frame()

	var stream stretch

	stream.first, stream.step = first, e.walk.Position.Step
	stream.add(low)

	switch {
	case e.walk.Position.Confirmed(end) && e.divides(low, next):
		// Frames that end at that length are foreign when the stream goes on with one that it still lacks.
		return e.holds(ctx, &stream, next)
	case e.renews(low, next):
		return e.begins(ctx, &stream, next)
	default:
		return false, nil
	}
}
