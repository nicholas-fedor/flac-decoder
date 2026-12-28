// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import "math"

// Place is a point in a file where a frame can start.
type Place struct {
	// Offset is the offset in the file.
	Offset int64
	// Sample is the index of the first sample there, or [Unknown].
	Sample int64
	// Stream is the offset in the FLAC stream itself, which leaves out the other bytes of an Ogg file. A move to the
	// place goes on counting from it. Two places compare only when the decoder has read on from one to the other. It
	// means nothing in a place that only bounds a search, such as the end of the stream. The metadata ends at 0. When
	// it is damaged or missing, every offset is below 0, since nothing shows where it ends.
	Stream int64
}

// Unknown is an index or an offset that only the next frame can tell. No sample of a stream has it, and no byte of a
// file.
const Unknown = math.MaxInt64

// Nowhere returns the place of a frame that is not there.
//
// Returns:
//   - Place: a place after every other one.
func Nowhere() Place {
	return Place{Offset: Unknown, Sample: Unknown, Stream: 0}
}

// Density returns how many samples there are for each byte of the file between an earlier place and this one.
//
// Parameters:
//   - before: the earlier place.
//
// Returns:
//   - float64: the number of samples.
func (p Place) Density(before Place) float64 {
	return float64(p.Sample-before.Sample) / float64(p.Offset-before.Offset)
}

// Estimate returns where a sample is when every sample up to another place takes as many bytes.
//
// Parameters:
//   - high: the other place.
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file, which lies between the two places.
func (p Place) Estimate(high Place, sample int64) int64 {
	switch {
	case sample <= p.Sample:
		return p.Offset
	case sample >= high.Sample:
		return high.Offset
	default:
	}

	share := float64(sample-p.Sample) / float64(high.Sample-p.Sample)

	return p.Offset + int64(share*float64(high.Offset-p.Offset))
}

// Since returns how many bytes of the FLAC stream lie between an earlier place and this one.
//
// Parameters:
//   - before: the earlier place. The decoder has read on from there to this one.
//
// Returns:
//   - int64: the number of bytes. The pages of other streams in an Ogg file do not count.
func (p Place) Since(before Place) int64 {
	return p.Stream - before.Stream
}
