// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "slices"

// origin is what some of the stretches in a file come from. The first one is the stream that the file starts with. The
// others are foreign frames and other streams, or the same stream after a part that the file lacks.
type origin struct {
	// since is the index of the sample that the stream had come to before the first stretch.
	since int64
	// first is the index of the first stretch.
	first int
	// top is the index of the stretch with the highest number, or of the last one of them.
	top int
	// foreign reports whether one of the stretches is foreign. The stream then never has any of the others either.
	foreign bool
}

// survey is what the frames of a file show.
type survey struct {
	// stretches are the stretches in the order of the file.
	stretches []stretch
	// origins are their origins, in the order of the file too.
	origins []origin
	// total is the length in STREAMINFO, or 0 when it is unknown. No stretch ends at 0.
	total int64
	// start is the index of the first sample of the audio. It is below that of the first stretch when silence stands
	// for frames before that one.
	start int64
	// compared is the number of pairs whose frames have been compared.
	compared int
	// crowded reports whether the file has more stretches than are told apart.
	crowded bool
}

// assign gives a stretch its origin.
//
// Parameters:
//   - at: the index of the stretch.
//   - index: the index of the origin, or the number of origins for a new one.
func (s *survey) assign(at, index int) {
	next := &s.stretches[at]

	next.origin = index

	if index == len(s.origins) {
		since := s.stretches[s.origins[0].top].next
		if before := s.stretches[at-1]; before.origin == 0 {
			since = before.next
		}

		s.origins = append(s.origins, origin{since: since, first: at, top: at, foreign: next.foreign})

		return
	}

	from := &s.origins[index]

	// Of two that differ, the one that comes later is foreign. The stream itself comes first.
	from.foreign = from.foreign || next.foreign && next.first.sample < from.since

	if next.next >= s.stretches[from.top].next {
		from.top = at
	}
}

// cut makes the last stretch go up to the limit, since what comes after it is not told apart.
//
// The stream itself goes on after foreign frames, since those say nothing about what comes after them. It also goes on
// after frames past a limit that the length in STREAMINFO confirms. A stretch that ends at that length keeps its end,
// unless the limit is there too.
//
// Parameters:
//   - limit: the end of the stream.
func (s *survey) cut(limit place) {
	at, confirmed := len(s.stretches)-1, limit.sample == s.total
	last := &s.stretches[at]

	if s.completes(last, nil) && !confirmed {
		return
	}

	index, moves := last.origin, limit.sample >= last.next

	if !s.owns(index) || confirmed && !moves {
		index, moves = 0, true
	}

	if moves {
		last.end, last.next = limit, limit.sample
	}

	s.assign(at, index)
}

// end returns the stretch that the stream ends with.
//
// It is the last one with the highest number, unless the length in STREAMINFO confirms the end of another one.
//
// Returns:
//   - stretch: the stretch.
func (s *survey) end() stretch {
	if row := s.completed(); row != nil {
		return *row
	}

	highest := s.stretches[s.origins[0].top]

	for index, each := range s.origins {
		if top := s.stretches[each.top]; top.end.sample > highest.end.sample && s.owns(index) {
			highest = top
		}
	}

	return highest
}

// merge makes one origin of two.
//
// Parameters:
//   - one: the index of an origin, or the number of origins for none.
//   - other: the index of another one.
//
// Returns:
//   - int: the index of the origin that both now have. It is that of the first one.
func (s *survey) merge(one, other int) int {
	into, from := min(one, other), max(one, other)

	for at := range s.stretches {
		if s.stretches[at].origin == from {
			s.assign(at, into)
		}
	}

	return into
}

// owns reports whether an origin can be the stream itself, which jumps to it over a part that the file lacks.
//
// Parameters:
//   - index: the index of the origin.
//
// Returns:
//   - bool: whether nothing in the file speaks against it.
func (s *survey) owns(index int) bool {
	jumped := &s.origins[index]

	// The stretches of an origin that has become one with another belong to that one.
	if jumped.foreign || s.stretches[jumped.first].origin != index {
		return false
	}

	// Another stream has started when its numbers pass the place that the stream has come to.
	passed := func(each stretch) bool {
		return s.origins[each.origin].foreign && each.next > jumped.since
	}

	if slices.ContainsFunc(s.stretches[:jumped.first], passed) {
		return false
	}

	for at := jumped.first + 1; at < len(s.stretches); at++ {
		each := &s.stretches[at]

		// The stream goes on without the frames, or they lie inside another origin.
		inside := s.resumes(each, index) || each.origin > 0 && each.origin < index
		if inside && !s.repeatsJump(at) {
			return false
		}
	}

	return true
}

// repeatsJump reports whether the numbers jump from the end of a stretch to an origin as they have done before.
//
// A repeat that goes over a jump holds it again. That speaks neither for the jump nor against it.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether they do.
func (s *survey) repeatsJump(at int) bool {
	if at+1 == len(s.stretches) {
		return false
	}

	from, to := s.stretches[at].next, s.stretches[at+1].origin

	for before := range at {
		if s.stretches[before].next == from && s.stretches[before+1].origin == to {
			return true
		}
	}

	return false
}

// resumes reports whether the stream goes on in a stretch from where it was before the frames of an origin came.
//
// Parameters:
//   - each: a stretch that comes after the first one of the origin.
//   - index: the index of the origin.
//
// Returns:
//   - bool: whether it does. Nothing comes before the first origin, so nothing goes on from there.
func (s *survey) resumes(each *stretch, index int) bool {
	came := &s.origins[index]
	lower := each.first.sample < s.stretches[came.first].first.sample

	return index > 0 && each.origin != index && !s.origins[each.origin].foreign && lower && each.next >= came.since
}

// source finds the origin of a stretch from its numbers and from the bytes before it.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - int: the index of the origin that came last among those that the stretch can go on from. It is the number of
//     origins when there is none.
func (s *survey) source(at int) int {
	next := &s.stretches[at]

	for index, before := range slices.Backward(s.stretches[:at]) {
		if s.origins[before.origin].top != index {
			continue
		}

		// The bytes that count only get fewer below.
		lost := next.first.offset - before.end.offset
		if !before.leads(next, lost) {
			continue
		}

		// Bytes with frames that the origin has already hold none of the missing ones. Nor do those in which the
		// stream goes on after foreign frames.
		for _, each := range s.stretches[index+1 : at] {
			if each.origin == before.origin || s.resumes(&each, before.origin) {
				lost -= each.bytes()
			}
		}

		if before.leads(next, lost) {
			return before.origin
		}
	}

	return len(s.origins)
}
