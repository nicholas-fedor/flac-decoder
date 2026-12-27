// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

// place is a point in a file where a frame can start.
type place struct {
	// offset is the offset in the file.
	offset int64
	// sample is the index of the first sample there, or unknown.
	sample int64
	// stream is the offset in the FLAC stream itself, which leaves out the other bytes of an Ogg file. A move to the
	// place goes on counting from it. Two places compare only when the decoder has read on from one to the other. It
	// means nothing in a place that only bounds a search, such as the end of the stream.
	stream int64
}

// density returns how many samples there are for each byte of the file between an earlier place and this one.
//
// Parameters:
//   - before: the earlier place.
//
// Returns:
//   - float64: the number of samples.
func (p place) density(before place) float64 {
	return float64(p.sample-before.sample) / float64(p.offset-before.offset)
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

// since returns how many bytes of the FLAC stream lie between an earlier place and this one.
//
// Parameters:
//   - before: the earlier place. The decoder has read on from there to this one.
//
// Returns:
//   - int64: the number of bytes. The pages of other streams in an Ogg file do not count.
func (p place) since(before place) int64 {
	return p.stream - before.stream
}
