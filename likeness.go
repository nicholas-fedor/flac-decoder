// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "github.com/nicholas-fedor/flac-decoder/frame"

// imprint tells a frame from any other. A frame that a stream repeats has the same one again.
type imprint struct {
	// header is the frame's header.
	header frame.Header
	// crc is the CRC-16 of the frame.
	crc int
	// silent reports whether it holds only silence, which frames of other streams can hold too.
	silent bool
}

// likeness is what a comparison of two stretches shows. A higher one outweighs a lower one.
type likeness int

// What a comparison shows.
const (
	// likenessNone means that the two have no frames with the same numbers.
	likenessNone likeness = iota
	// likenessSilent means that those frames are the same silence. Two streams can share it.
	likenessSilent
	// likenessStart means that those frames are the same audio from the number 0 on. Two streams can start with it.
	likenessStart
	// likenessSame means that those frames are the same audio, which only a repeat has.
	likenessSame
	// likenessOther means that one of them differs.
	likenessOther
)

// Limits of the comparisons.
const (
	// maxCompared is the most frames that are compared in one place. Many streams start with silence, and eight frames
	// of the usual size cover 0.7 seconds of it.
	maxCompared = 8
	// maxComparisons is the most pairs of stretches whose frames are compared to find their origins. Damage gives few
	// that have the same numbers, but a crafted file could have thousands.
	maxComparisons = 120
)

// meets reports whether another stretch can have frames with the same numbers.
//
// Parameters:
//   - other: the other stretch. Its numbers count the same.
//
// Returns:
//   - bool: whether it can.
func (s *stretch) meets(other *stretch) bool {
	return s.first.sample < other.next && other.first.sample < s.next
}

// covered reports whether a comparison with an earlier stretch shows nothing new. Another stretch of the same origin
// then has all the numbers that the two share.
//
// Of those that have the same numbers, the first one counts. Each origin therefore has one that is compared.
//
// Parameters:
//   - at: the index of the stretch.
//   - before: the index of the earlier one.
//
// Returns:
//   - bool: whether one does.
func (s *survey) covered(at, before int) bool {
	next, other := &s.stretches[at], &s.stretches[before]
	from, to := max(next.first.sample, other.first.sample), min(next.next, other.next)

	for index := range at {
		each := &s.stretches[index]
		if each.origin != other.origin {
			continue
		}

		low, high := max(next.first.sample, each.first.sample), min(next.next, each.next)
		if low <= from && to <= high && (index < before || low < from || to < high) {
			return true
		}
	}

	return false
}

// startsAgain reports whether a later stretch starts with the number 0. The stream has started again there, or another
// one has started that can share its first frames.
//
// Returns:
//   - bool: whether one of those whose origin is known does.
func (s *survey) startsAgain() bool {
	for index := 1; index < s.traced; index++ {
		if s.stretches[index].first.header.Number == 0 {
			return true
		}
	}

	return false
}

// unite makes one origin of all those that have the same frames as a stretch.
//
// Parameters:
//   - shown: what the frames of each origin show beside those of the stretch.
//
// Returns:
//   - int: the index of that origin, or the number of origins when none has the same frames.
//   - likeness: what all of them show together.
func (s *survey) unite(shown []likeness) (int, likeness) {
	same, together := len(shown), likenessNone

	for index, each := range shown {
		if each == likenessNone || each == likenessOther {
			continue
		}

		if same == len(shown) {
			same = index
		}

		// Frames that two streams can share prove nothing where others have shown that the two differ.
		if same == 0 && s.origins[index].foreign && min(shown[0], each) < likenessSame {
			continue
		}

		together = max(together, each)

		for at := range s.traced {
			if s.stretches[at].origin == index {
				s.assign(at, same)
			}
		}
	}

	return same, together
}
