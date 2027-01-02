// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// Enter moves to a sample in a scope whose numbers only go up. Every search keeps to that scope until the walker
// leaves it.
//
// Parameters:
//   - ctx: cancels the search.
//   - within: the scope.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) Enter(ctx context.Context, within timeline.Scope, sample int64) error {
	w.Position.Scope = within

	w.MoveTo(within.Start)

	// With numbers that only go up, the search has nothing to tell.
	_, err := w.approach(ctx, sample, w.Position.Whole())

	return err
}

// Leave goes back to the start of the scope that the walker had before it entered another one.
//
// Parameters:
//   - before: the position at that time.
//
//nolint:gocritic // A deferred call needs a copy of the position, since the walker moves on until then.
func (w *Walker) Leave(before timeline.Position) {
	w.Position = before

	w.MoveTo(w.Position.Start)
}

// Reach moves on to a sample.
//
// Parameters:
//   - ctx: cancels the search for the sample.
//   - sample: its index, which is above that of the last call.
//
// Returns:
//   - bool: whether a whole frame has it. The walker then stands after that frame.
//   - error: a read or seek error, or the context's error.
func (w *Walker) Reach(ctx context.Context, sample int64) (bool, error) {
	// A caller can come here many times. With a crafted file, decoding each frame on the way could then mean thousands
	// of them each time.
	for w.end == nil && w.Position.Step.Bound(w.Position.Last) <= sample {
		header, err := w.NextHeader(ctx, w.Position.Limit.Offset)
		if errors.Is(err, source.ErrRead) {
			return false, err
		}

		if err == nil && w.Position.Step.Bound(header) <= sample {
			w.Source.Pass(1)

			continue
		}

		err = w.Next(ctx, w.Position.Limit.Offset)
		if err != nil {
			return false, err
		}

		break
	}

	return w.Here().Sample <= sample && sample < w.Position.Step.Bound(w.Position.Last), nil
}

// Try makes a move that can fail. When it fails, the walker goes back to where it stood.
//
// The parts of the file that the move has found stay.
//
// Parameters:
//   - move: the move.
//
// Returns:
//   - error: the error of the move.
func (w *Walker) Try(move func() error) error {
	before, mark := *w, w.Source.Mark()

	w.Block, w.spare = w.spare, w.Block

	err := move()
	if err != nil {
		// Only the source, the spare block and what is known of the file differ from before.
		before.spare, before.Parts = w.Block, w.Parts

		*w = before

		w.Source.Return(mark)
	}

	return err
}
