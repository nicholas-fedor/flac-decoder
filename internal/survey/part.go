// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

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
//   - stream: the scope of the stream, once its start and its end are final. The walker counts every number in it like
//     the first ones, whatever those of a stretch count.
//
// Returns:
//   - []timeline.Part: the parts. The first one starts with the audio. An empty survey has none.
func (s *survey) parts(stream timeline.Scope) []timeline.Part {
	if len(s.stretches) == 0 {
		return nil
	}

	limit, step := stream.Limit, stream.Found
	first := s.stretches[0].first.Counted(step)
	order := s.rank(limit.Offset, step)
	parts := make([]timeline.Part, 0, len(order)+1)

	for _, at := range order {
		each, before := &s.stretches[at], first
		if at > 0 {
			before = s.stretches[at-1].last.Counted(step)
		}

		// The limit also counts the silence for damaged frames after the last whole one.
		high := limit
		if each.until < limit.Offset {
			high = timeline.Place{Offset: each.until, Sample: step.After(each.last.Header), Stream: 0}
		}

		parts = append(parts, timeline.Part{Low: each.first.Counted(step), High: high, Before: before})
	}

	// The frames that are not told apart can hold any other sample.
	if s.hides(limit.Offset) {
		parts = append(parts, timeline.Part{Low: first, High: limit, Before: first})
	}

	// The audio can start before the first frame, with silence.
	parts[0].Low, parts[0].Before = stream.Start, stream.Start

	return parts
}

// rank returns the stretches that can be the stream's own, the most likely ones first. Foreign frames can have the same
// indexes. Equally likely stretches are in the order of the file.
//
// Parameters:
//   - limit: the offset where the stream ends.
//   - step: what the numbers of the stream count.
//
// Returns:
//   - []int: the indexes of the stretches.
func (s *survey) rank(limit int64, step timeline.Numbering) []int {
	count := sort.Search(len(s.stretches), func(at int) bool { return s.stretches[at].first.Offset >= limit })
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
		if each.first.Counted(step).Sample >= told[0].first.Counted(step).Sample || sizes[each.origin] >= sizes[0] {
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
	sizes[0], sizes[last] = math.MaxInt64, math.MaxInt64

	slices.SortStableFunc(order, func(one, other int) int {
		return cmp.Compare(sizes[told[other].origin], sizes[told[one].origin])
	})

	return order
}
