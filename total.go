// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "slices"

// outweigh is how many times the bytes of foreign frames those of a stream have to take to tell the two apart. Foreign
// frames are few beside a stream.
const outweigh = 4

// completed returns the stretch that the stream ends with, by the length in STREAMINFO.
//
// It is the last one that is not foreign. When there is no other, a foreign one counts too if the stream can go on with
// its first frame, or if the file seems to start with foreign frames. Those of the stream then look foreign.
//
// Returns:
//   - *stretch: the stretch, or nil when none ends at that length.
func (s *survey) completed() *stretch {
	var foreign, next *stretch

	for at := range slices.Backward(s.stretches) {
		row := &s.stretches[at]

		switch {
		case !s.completes(row, next):
		case !s.origins[row.origin].foreign:
			return row
		case foreign == nil && (s.lacks(at, row.first.sample) || s.outweighs(at)):
			foreign = row
		default:
		}

		next = row
	}

	return foreign
}

// completes reports whether a stretch ends at the length in STREAMINFO.
//
// The length proves nothing when the numbers go on after it, or when they count something else than those of the first
// stretch.
//
// Parameters:
//   - row: the stretch.
//   - next: the one after it, or nil when there is none.
//
// Returns:
//   - bool: whether it does.
func (s *survey) completes(row, next *stretch) bool {
	goesOn := next != nil && next.first.sample == row.next

	return row.end.sample == s.total && row.step == s.stretches[0].step && !goesOn
}

// lacks reports whether none of the first stretches covers a sample inside the length in STREAMINFO.
//
// The stream can then go on with that sample.
//
// Parameters:
//   - count: the number of those stretches.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether none has. It is false when that length is unknown.
func (s *survey) lacks(count int, sample int64) bool {
	// Silence stands for the frames that are missing between the start of the audio and the first stretch.
	silent := s.start <= sample && sample < s.stretches[0].first.sample

	return sample < s.total && !silent && !slices.ContainsFunc(s.stretches[:count], func(each stretch) bool {
		return each.first.sample <= sample && sample < each.next
	})
}

// outweighs reports whether a stretch takes so many bytes that the frames before it are the foreign ones.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether it takes at least four times as many as the origins that came before its own.
func (s *survey) outweighs(at int) bool {
	var before int64

	row := &s.stretches[at]

	for index := range s.stretches {
		each := &s.stretches[index]
		if each.origin < row.origin {
			before += each.bytes()
		}
	}

	return row.bytes() >= outweigh*before
}

// strays reports whether the last stretch looks like foreign frames, before the origins are known.
//
// It then goes back to a frame that the stream has had, and it takes few bytes beside the stretches before it.
//
// Returns:
//   - bool: whether it does.
func (s *survey) strays() bool {
	var before int64

	at := len(s.stretches) - 1
	last := &s.stretches[at]

	for index := range at {
		before += s.stretches[index].bytes()
	}

	return !s.lacks(at, last.first.sample) && before >= outweigh*last.bytes()
}

// confirmed reports whether the length in STREAMINFO ends at a sample.
//
// A length of 0 is an unknown one.
//
// Parameters:
//   - end: the index of the first sample after the end.
//
// Returns:
//   - bool: whether it does.
func (d *Decoder) confirmed(end int64) bool {
	return end > 0 && end == d.total
}
