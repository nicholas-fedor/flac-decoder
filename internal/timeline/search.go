// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

// Search is a search of a file for a sample.
type Search struct {
	// Low is the start of a whole frame, or of the audio, that is not after the sample.
	Low Place
	// High is a place after which no frame before the sample starts.
	High Place
	// lead is how many bytes before the estimated offset of the sample a probe looks. The first
	// whole frame after that mostly starts before the sample.
	lead int64
	// slow is how many probes in a row have ruled out few of the bytes between the two places.
	slow int
	// Broken reports whether the index of a frame was not between those of the two places.
	Broken bool
}

// Limits of a search.
const (
	// minReach is the fewest bytes that hold a few frames.
	minReach = 32 << 10
	// reachFrames is how many large frames they hold.
	reachFrames = 3
	// maxSlow is how many slow probes in a row make the next one look further than the estimate. Those after
	// it halve the bytes.
	maxSlow = 2
	// slowShare divides the bytes between two places. A probe that rules out less than that is slow.
	slowShare = 4
)

// NewSearch returns a search of a part of the file.
//
// Parameters:
//   - within: the part.
//   - frame: the size in bytes of the largest frame decoded so far.
//
// Returns:
//   - Search: the search.
func NewSearch(within Part, frame int64) Search {
	return Search{Low: within.Low, High: within.High, lead: Reach(frame), slow: 0, Broken: false}
}

// Reach returns how many bytes hold a few frames.
//
// Parameters:
//   - frame: the size of a large frame in bytes.
//
// Returns:
//   - int64: the number of bytes, which is at least 32 KiB.
func Reach(frame int64) int64 {
	return max(minReach, reachFrames*frame)
}

// Aim returns where the next probe looks.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file. It is at most that of the low place when the sample is so near
//     that decoding from there finds it.
func (s *Search) Aim(sample int64) int64 {
	estimate := s.Low.Estimate(s.High, sample)

	at := estimate - s.lead
	if s.slow < maxSlow || at <= s.Low.Offset {
		return at
	}

	middle := s.Low.Offset + (s.High.Offset-s.Low.Offset)/2 - s.lead
	if s.slow == maxSlow {
		// Near the low place, good probes rule out few bytes too. Twice as far mostly passes the sample.
		return min(middle, at+estimate-s.Low.Offset)
	}

	return middle
}

// Narrow leaves out the bytes that a probe has ruled out. It notes when the index of the frame does not fit in.
//
// Parameters:
//   - sample: the index of the sample.
//   - at: the offset the probe looked at.
//   - found: where the first whole frame after that starts, or a place after every other one.
func (s *Search) Narrow(sample, at int64, found Place) {
	between := s.High.Offset - s.Low.Offset

	if found.Offset != Unknown && (found.Sample < s.Low.Sample || found.Sample >= s.High.Sample) {
		s.Broken = true
	}

	if found.Offset == Unknown || found.Sample > sample {
		s.High = Place{Offset: at, Sample: min(found.Sample, s.High.Sample), Stream: 0}
	} else {
		s.Low = found
	}

	if between-(s.High.Offset-s.Low.Offset) < between/slowShare {
		s.slow++
	} else {
		s.slow = 0
	}
}
