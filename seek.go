// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"sort"
)

// place is a point in a file where a frame can start.
type place struct {
	// offset is the offset in the file.
	offset int64
	// sample is the index of the first sample there, or unknown.
	sample int64
}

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
func (d *Decoder) approach(ctx context.Context, sample int64, within part) (bool, error) {
	left := search{low: within.low, high: within.high, lead: max(minLead, leadFrames*d.largest), slow: 0, broken: false}
	stands := false

	// The sample lies on one side of the frame decoded last. Where the numbers are broken before that frame, the
	// sample can lie on both sides.
	if here := d.here(); within.holds(here) && !d.position.broken {
		left.narrow(sample, here.offset, here)

		// A sample after that frame needs no way back to it.
		stands = left.low == here && d.position.next <= sample && !d.atLimit()
	}

	at := d.seekPoint(sample, left.lead)
	if at <= left.low.offset || at >= left.high.offset {
		at = left.aim(sample)
	}

	for at > left.low.offset {
		found, err := d.probe(ctx, at, left.high.offset)
		if err != nil {
			return false, err
		}

		left.narrow(sample, at, found)

		stands = left.low == found
		at = left.aim(sample)
	}

	// The decoder mostly stands after the frame to go on from.
	if !stands {
		d.moveTo(left.low)
	}

	return !left.broken, nil
}

// here returns the place of the frame decoded last.
//
// Returns:
//   - place: where the frame starts, or a place after every other one when none was decoded since the last
//     move, or when the stream has ended.
func (d *Decoder) here() place {
	if d.position.last.BlockSize == 0 {
		return place{offset: unknown, sample: unknown}
	}

	return place{offset: d.current, sample: d.position.last.FirstSample(d.position.step)}
}

// moveTo moves to a place in the file and forgets what was decoded.
//
// Parameters:
//   - to: the place.
func (d *Decoder) moveTo(to place) {
	d.source.moveTo(to.offset)
	d.position.moveTo(to.sample)
	d.block.drop()

	d.current, d.size, d.resynced = to.offset, 0, false
	d.end = nil

	// Work done elsewhere in the file must not cost a frame here.
	d.waste = 0
}

// past returns the place right after the frame decoded last.
//
// Returns:
//   - place: where the frame ends, and the index of the first sample after it. The index also counts the silence for
//     damaged frames after that one when the stream has ended.
func (d *Decoder) past() place {
	return place{offset: d.current + d.size, sample: d.position.next}
}

// probe decodes the first whole frame that starts between two offsets.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - place: where the frame starts, or a place after every other one when there is none.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) probe(ctx context.Context, from, until int64) (place, error) {
	d.moveTo(place{offset: from, sample: unknown})

	err := d.nextFrame(ctx, until)

	return d.here(), err
}

// seekPoint returns where to look for a sample by the seek table. That is a little before its offset if each
// sample between the two points around it took the same number of bytes, but not before the first of them.
//
// Parameters:
//   - sample: the index of the sample.
//   - lead: how many bytes before that offset to look.
//
// Returns:
//   - int64: the offset in the file, or 0 when the table does not say.
func (d *Decoder) seekPoint(sample, lead int64) int64 {
	// The points of a damaged table can be in any order. The search then gives any of them.
	after := sort.Search(len(d.seekTable), func(at int) bool { return d.seekTable[at].Sample > sample })

	// The end of the file is a better guide to the end of the audio than the last point.
	if after == 0 || sample >= d.limit.sample {
		return 0
	}

	point := d.seekTable[after-1]
	low, high := place{offset: d.first + point.Offset, sample: point.Sample}, d.limit

	if after < len(d.seekTable) {
		high = place{offset: d.first + d.seekTable[after].Offset, sample: d.seekTable[after].Sample}
	}

	return max(low.offset, low.estimate(high, sample)-lead)
}

// estimate returns where a sample is when every sample up to another place takes as many bytes.
//
// Parameters:
//   - high: the other place.
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file, which lies between the two places.
func (p place) estimate(high place, sample int64) int64 {
	switch {
	case sample <= p.sample:
		return p.offset
	case sample >= high.sample:
		return high.offset
	default:
	}

	share := float64(sample-p.sample) / float64(high.sample-p.sample)

	return p.offset + int64(share*float64(high.offset-p.offset))
}
