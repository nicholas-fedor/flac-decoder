// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"

	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// Find moves to a sample, or to the end when the stream ends before it.
//
// When the numbers of the frames on the way do not fit together, it reads every header once. The search then keeps to
// the part of the file that holds the sample. When the move fails, the walker stays where it was.
//
// Parameters:
//   - ctx: cancels the search.
//   - walker: the walker, after [Measure].
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func Find(ctx context.Context, walker *walk.Walker, sample int64) error {
	return walker.Try(func() error {
		fits, err := walker.Locate(ctx, sample)
		if err != nil || fits {
			return err
		}

		found, err := explorer{walk: walker}.inspect(ctx)
		if err != nil {
			return err
		}

		found.cut()

		walker.Parts = found.parts(walker.Position.Scope)

		_, err = walker.Locate(ctx, sample)

		return err
	})
}
