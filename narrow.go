// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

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
	// broken reports whether the index of a frame was not between those of the two places.
	broken bool
}

// Limits of a search.
const (
	// minLead is the fewest bytes that a probe looks before the estimate.
	minLead = 32 << 10
	// leadFrames is the fewest frames it looks before the estimate, each as large as the largest one
	// decoded so far.
	leadFrames = 3
	// maxSlow is how many slow probes in a row make the next one look further than the estimate. Those after
	// it halve the bytes.
	maxSlow = 2
	// half divides the bytes between two places.
	half = 2
	// quarter divides them too. A probe that rules out less than that is slow.
	quarter = 4
)

// aim returns where the next probe looks.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file. It is at most that of the low place when the sample is so near
//     that decoding from there finds it.
func (s *search) aim(sample int64) int64 {
	estimate := s.low.estimate(s.high, sample)

	at := estimate - s.lead
	if s.slow < maxSlow || at <= s.low.offset {
		return at
	}

	middle := s.low.offset + (s.high.offset-s.low.offset)/half - s.lead
	if s.slow == maxSlow {
		// Near the low place, good probes rule out few bytes too. Twice as far mostly passes the sample.
		return min(middle, at+estimate-s.low.offset)
	}

	return middle
}

// narrow leaves out the bytes that a probe has ruled out. It notes when the index of the frame does not fit in.
//
// Parameters:
//   - sample: the index of the sample.
//   - at: the offset the probe looked at.
//   - found: where the first whole frame after that starts, or a place after every other one.
func (s *search) narrow(sample, at int64, found place) {
	between := s.high.offset - s.low.offset

	if found.offset != unknown && (found.sample < s.low.sample || found.sample >= s.high.sample) {
		s.broken = true
	}

	if found.offset == unknown || found.sample > sample {
		s.high = place{offset: at, sample: min(found.sample, s.high.sample), stream: 0}
	} else {
		s.low = found
	}

	if between-(s.high.offset-s.low.offset) < between/quarter {
		s.slow++
	} else {
		s.slow = 0
	}
}
