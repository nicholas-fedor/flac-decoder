// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"sort"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// approach moves to a whole frame, or to the start of a part of the file, a little before a sample. The decoder can
// already have decoded the frame.
//
// The bytes left to search get fewer with every probe, so the search ends whatever the numbers in
// the frames say.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//   - within: the part to search.
//
// Returns:
//   - bool: whether the indexes that the search has met go up with the offsets.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) approach(ctx context.Context, sample int64, within timeline.Part) (bool, error) {
	left := timeline.NewSearch(within, d.largest)
	stands := false

	// The sample lies on one side of the frame decoded last. Where the numbers are broken before that frame, the
	// sample can lie on both sides.
	if here := d.here(); within.Holds(here) && !d.position.Broken {
		left.Narrow(sample, here.Offset, here)

		// A sample after that frame needs no way back to it.
		stands = left.Low == here && d.position.Next <= sample && !d.atLimit()
	}

	at := d.seekPoint(sample)
	if at <= left.Low.Offset || at >= left.High.Offset {
		at = left.Aim(sample)
	}

	for at > left.Low.Offset {
		found, err := d.probe(ctx, at, left.High.Offset)
		if err != nil {
			return false, err
		}

		left.Narrow(sample, at, found)

		stands = left.Low == found
		at = left.Aim(sample)
	}

	// The decoder mostly stands after the frame to go on from.
	if !stands {
		d.moveTo(left.Low)
	}

	return !left.Broken, nil
}

// here returns the place of the frame decoded last.
//
// Returns:
//   - timeline.Place: where the frame starts, or a place after every other one when none was decoded since
//     the last move, or when the stream has ended.
func (d *Decoder) here() timeline.Place {
	if d.position.Last.BlockSize == 0 {
		return timeline.Nowhere()
	}

	sample := d.position.Last.FirstSample(int(d.position.Step))

	return timeline.Place{Offset: d.current, Sample: sample, Stream: d.stream}
}

// moveTo moves to a place in the file and forgets what was decoded.
//
// Parameters:
//   - to: the place.
func (d *Decoder) moveTo(to timeline.Place) {
	d.source.MoveTo(to)
	d.position.MoveTo(to.Sample)
	d.block.Drop()

	d.current, d.size, d.resynced = to.Offset, 0, false
	d.stream, d.coded = to.Stream, 0
	d.end = nil

	// Work done elsewhere in the file must not cost a frame here.
	d.waste = 0
}

// past returns the place right after the frame decoded last.
//
// Returns:
//   - timeline.Place: where the frame ends, and the index of the first sample after it. The index also counts the
//     silence for damaged frames after that one when the stream has ended.
func (d *Decoder) past() timeline.Place {
	return timeline.Place{Offset: d.current + d.size, Sample: d.position.Next, Stream: d.stream + d.coded}
}

// probe decodes the first whole frame that starts between two offsets.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - timeline.Place: where the frame starts, or a place after every other one when there is none.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) probe(ctx context.Context, from, until int64) (timeline.Place, error) {
	d.moveTo(timeline.Place{Offset: from, Sample: timeline.Unknown, Stream: 0})

	err := d.nextFrame(ctx, until)

	return d.here(), err
}

// seekPoint returns where to look for a sample by the seek table. That is a little before its offset if each
// sample between the two points around it took the same number of bytes, but not before the first of them.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file, or 0 when the table does not say.
func (d *Decoder) seekPoint(sample int64) int64 {
	// The points of a damaged table can be in any order. The search then gives any of them.
	after := sort.Search(len(d.seekTable), func(at int) bool { return d.seekTable[at].Sample > sample })

	// The end of the file is a better guide to the end of the audio than the last point.
	if after == 0 || sample >= d.position.Limit.Sample {
		return 0
	}

	point := d.seekTable[after-1]
	low, high := timeline.Place{Offset: d.first + point.Offset, Sample: point.Sample, Stream: 0}, d.position.Limit

	if after < len(d.seekTable) {
		high = timeline.Place{Offset: d.first + d.seekTable[after].Offset, Sample: d.seekTable[after].Sample, Stream: 0}
	}

	return max(low.Offset, low.Estimate(high, sample)-timeline.Reach(d.largest))
}
