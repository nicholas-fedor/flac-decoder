// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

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
	stats, followed := d.stats, d.position.Followed

	fits, err := d.locate(ctx, sample)
	if err != nil || fits || len(d.parts) > 0 {
		return err
	}

	d.stats, d.position.Followed = stats, followed

	found, err := d.inspect(ctx)
	if err != nil {
		return err
	}

	found.cut()

	d.parts = found.parts(d.position.Scope)

	_, err = d.locate(ctx, sample)

	return err
}

// bridge moves to the first frame of a part from the frame before it. The silence for the samples that the stream lacks
// between the two then comes first.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - within: the part.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) bridge(ctx context.Context, within timeline.Part) error {
	d.moveTo(within.Before)

	// The frame before the gap can have a higher index than the sample.
	for d.end == nil && d.current < within.Low.Offset {
		err := d.nextFrame(ctx, source.NoLimit)
		if err != nil {
			return err
		}
	}

	// The bytes passed over come before the frame, which Read still gives.
	if d.resynced {
		d.stats.Resyncs++
	}

	return nil
}

// locate searches once, by what is known of the file, and tells whether the numbers of the frames can be relied on.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether the numbers of the frames on the way fit together. Otherwise the place can be a wrong one.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) locate(ctx context.Context, sample int64) (bool, error) {
	var err error

	within, fits := d.position.PartOf(d.parts, sample), true

	if sample >= within.Low.Sample {
		fits, err = d.approach(ctx, sample, within)
	} else {
		err = d.bridge(ctx, within)
	}

	if err != nil {
		return false, err
	}

	err = d.advance(ctx, sample)

	return fits && !d.position.Broken && !d.odd(), err
}

// odd reports whether the frame decoded last cannot be one of the stream by the size of its block. Where the numbers
// count frames, only the last block of a stream has another size than the others.
//
// Returns:
//   - bool: whether it cannot.
func (d *Decoder) odd() bool {
	last := d.position.Last
	size := int64(last.BlockSize)

	return size > 0 && size != d.position.Step.Unit(last) && d.past().Offset < d.position.Limit.Offset
}
