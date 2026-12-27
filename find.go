// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "context"

// find moves to a sample, or to the end when the stream ends before it.
//
// When the numbers of the frames on the way do not fit together, it reads every header once. The search then keeps to
// the part of the file that holds the sample.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) find(ctx context.Context, sample int64) error {
	fits, err := d.walk.Locate(ctx, sample)
	if err != nil || fits {
		return err
	}

	found, err := d.inspect(ctx)
	if err != nil {
		return err
	}

	found.cut()

	d.walk.Parts = found.parts(d.walk.Position.Scope)

	_, err = d.walk.Locate(ctx, sample)

	return err
}
