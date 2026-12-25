// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"cmp"
	"slices"
	"sort"
)

// part is a part of the file in which the indexes only go up, as far as is known.
type part struct {
	// low is the start of the first frame, or of the audio.
	low place
	// high is an offset after the last frame, and an index that none of the frames reaches.
	high place
	// before is the last frame before the part, or the start of the audio. The silence for the samples that the
	// stream lacks before the part shows only from there.
	before place
}

// holds reports whether a frame starts in the part.
//
// Parameters:
//   - at: where the frame starts.
//
// Returns:
//   - bool: whether it does.
func (p *part) holds(at place) bool {
	return p.low.offset <= at.offset && at.offset < p.high.offset
}

// hides reports whether frames that are not told apart come before an offset.
//
// They all come after the last stretch.
//
// Parameters:
//   - limit: the offset.
//
// Returns:
//   - bool: whether some do.
func (s *survey) hides(limit int64) bool {
	return s.stretches[len(s.stretches)-1].until < limit
}

// parts returns the parts of the file. Those that are most likely the stream's own come first.
//
// Parameters:
//   - limit: the end of the stream.
//   - step: the number of samples that one step of a number stands for. The decoder counts every number up to the limit
//     like this, whatever those of a stretch count.
//
// Returns:
//   - []part: the parts, at least one. The first one starts with the first frame.
func (s *survey) parts(limit place, step int) []part {
	first := s.stretches[0].first.counted(step)
	order := s.rank(limit.offset, step)
	parts := make([]part, 0, len(order)+1)

	for _, at := range order {
		each, before := &s.stretches[at], first
		if at > 0 {
			before = s.stretches[at-1].last.counted(step)
		}

		// The limit also counts the silence for damaged frames after the last whole one.
		high := limit
		if each.until < limit.offset {
			end := each.last.counted(step).sample + int64(each.last.header.BlockSize)

			high = place{offset: each.until, sample: end, stream: 0}
		}

		parts = append(parts, part{low: each.first.counted(step), high: high, before: before})
	}

	// The frames that are not told apart can hold any other sample.
	if s.hides(limit.offset) {
		parts = append(parts, part{low: first, high: limit, before: first})
	}

	return parts
}

// rank returns the stretches that can be the stream's own, the most likely ones first. Foreign frames can have the same
// indexes. Equally likely stretches are in the order of the file.
//
// Parameters:
//   - limit: the offset where the stream ends.
//   - step: the number of samples that one step of a number stands for in the stream.
//
// Returns:
//   - []int: the indexes of the stretches.
func (s *survey) rank(limit int64, step int) []int {
	count := sort.Search(len(s.stretches), func(at int) bool { return s.stretches[at].first.offset >= limit })
	last, told := s.stretches[count-1].origin, s.stretches[:count]

	// Beyond the limits of a survey, the last stretch holds all that is not told apart.
	if s.hides(limit) {
		told = told[:count-1]
	}

	// The number of bytes that each origin takes.
	sizes := make(map[int]int64, len(s.origins))
	for at := range told {
		sizes[told[at].origin] += told[at].bytes()
	}

	order := make([]int, 0, len(told))

	for at := range told {
		each := &told[at]

		// Either the frames with lower indexes than the first one are foreign, or the first ones are. Foreign frames
		// take fewer bytes than the stream.
		if each.first.counted(step).sample >= told[0].first.counted(step).sample || sizes[each.origin] >= sizes[0] {
			order = append(order, at)
		}
	}

	// Those with a frame that differs from one of the first origin come last, whatever their size.
	for index, each := range s.origins {
		if each.foreign {
			sizes[index] = 0
		}
	}

	// The stream starts with the first origin and ends with the last one.
	sizes[0], sizes[last] = unknown, unknown

	slices.SortStableFunc(order, func(one, other int) int {
		return cmp.Compare(sizes[told[other].origin], sizes[told[one].origin])
	})

	return order
}

// partOf returns the part of the file to search for a sample.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - part: the first part that can hold the sample. When there is none, it is the one with the next higher index, or
//     the whole file for an index below that of the start of the audio.
func (d *Decoder) partOf(sample int64) part {
	chosen, next := part{low: d.audio, high: d.limit, before: d.audio}, int64(unknown)

	for at, each := range d.parts {
		// The audio can start before the first frame, with silence.
		if at == 0 {
			each.low, each.before = d.audio, d.audio
		}

		// The end of the stream belongs to the part before it.
		if each.low.sample <= sample && (sample < each.high.sample || each.high == d.limit) {
			return each
		}

		if d.audio.sample <= sample && sample < each.low.sample && each.low.sample < next {
			chosen, next = each, each.low.sample
		}
	}

	return chosen
}
