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

// search is a search of a file for a sample.
type search struct {
	// low is the start of a whole frame, or of the audio, that is not after the sample.
	low place
	// high is a place after which no frame before the sample starts.
	high place
	// lead is how many bytes before the estimated offset of the sample a probe looks. The first
	// whole frame after that mostly starts before the sample.
	lead int64
	// slow is how many probes in a row have ruled out few of the bytes between low and high.
	slow int
}

// Limits of a search.
const (
	// minLead is the fewest bytes that a probe looks before the estimate.
	minLead = 32 << 10
	// leadFrames is the fewest frames it looks before the estimate, each as large as the largest one
	// decoded so far.
	leadFrames = 3
	// maxSlow is how many slow probes in a row make the next one halve the bytes.
	maxSlow = 2
	// half divides the bytes between two places.
	half = 2
	// quarter divides them too. A probe that rules out less than that is slow.
	quarter = 4
)

// approach moves to a whole frame, or to the start of the audio, a little before a sample. The block
// can already hold the frame.
//
// The bytes left to search get fewer with every probe, so the search ends whatever the numbers in
// the frames say.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) approach(ctx context.Context, sample int64) error {
	left := search{low: d.audio, high: d.limit, lead: max(minLead, leadFrames*d.largest), slow: 0}
	decoded := false

	at := d.seekPoint(sample)
	if at <= left.low.offset || at >= left.high.offset {
		at = left.aim(sample)
	}

	for at > left.low.offset {
		found, err := d.probe(ctx, at, left.high.offset)
		if err != nil {
			return err
		}

		left.narrow(sample, at, found)

		decoded = left.low == found
		at = left.aim(sample)
	}

	// The last probe has mostly decoded the frame to go on from.
	if !decoded {
		d.moveTo(left.low)
	}

	return nil
}

// locate moves to a sample, or to the end when the stream ends before it.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) locate(ctx context.Context, sample int64) error {
	err := d.approach(ctx, sample)
	if err != nil {
		return err
	}

	d.from = sample

	return d.advance(ctx)
}

// moveTo moves to a place in the file and forgets what was decoded.
//
// Parameters:
//   - to: the place.
func (d *Decoder) moveTo(to place) {
	d.source.moveTo(to.offset)
	d.position.moveTo(to.sample)
	d.block.drop()

	d.current, d.size = to.offset, 0
	d.end, d.from = nil, 0

	// Work done elsewhere in the file must not cost a frame here.
	d.waste = 0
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
	if err != nil || d.block.left() == 0 {
		return place{offset: unknown, sample: unknown}, err
	}

	return place{offset: d.current, sample: d.Position()}, nil
}

// seekPoint returns where the seek table says that a frame before a sample starts.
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
	if after == 0 || sample >= d.limit.sample {
		return 0
	}

	return d.first + d.seekTable[after-1].Offset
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

// aim returns where the next probe looks.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file. It is at most that of the low place when the sample is so near
//     that decoding from there finds it.
func (s *search) aim(sample int64) int64 {
	at := s.low.estimate(s.high, sample) - s.lead

	if s.slow >= maxSlow && at > s.low.offset {
		at = s.low.offset + (s.high.offset-s.low.offset)/half - s.lead
	}

	return at
}

// narrow leaves out the bytes that a probe has ruled out.
//
// Parameters:
//   - sample: the index of the sample.
//   - at: the offset the probe looked at.
//   - found: where the first whole frame after that starts, or a place after every other one.
func (s *search) narrow(sample, at int64, found place) {
	between := s.high.offset - s.low.offset

	if found.offset == unknown || found.sample > sample {
		s.high = place{offset: at, sample: min(found.sample, s.high.sample)}
	} else {
		s.low = found
	}

	if between-(s.high.offset-s.low.offset) < between/quarter {
		s.slow++
	} else {
		s.slow = 0
	}
}
