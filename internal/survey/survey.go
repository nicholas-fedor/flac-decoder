// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import "github.com/nicholas-fedor/flac-decoder/internal/timeline"

// survey is what the frames of a file show.
type survey struct {
	// stretches are the stretches in the order of the file.
	stretches []stretch
	// origins are their origins, in the order of the file too.
	origins []origin
	// within is the part of the file that it covers. The survey keeps a length in STREAMINFO that no stretch of the
	// stream ends at, unless the pages of an Ogg file show that it is wrong.
	within timeline.Scope
	// traced is the number of stretches whose origin is known.
	traced int
	// compared is the number of pairs whose frames have been compared since the first origin was set.
	compared int
	// crowded reports whether the file has more stretches than are told apart.
	crowded bool
}

// maxStretches is the most stretches that are told apart. In a file with more, the numbers are no guide. The work
// to tell them apart grows faster than their number.
const maxStretches = 256

// add puts a stretch of one frame at the end of the survey. The frame joins the last stretch instead when it goes on
// from there. No frame does after a marker, nor once the origin of that stretch is known.
//
// Parameters:
//   - next: the stretch.
//
// Returns:
//   - bool: whether the survey had room for it.
func (s *survey) add(next *stretch) bool {
	count := len(s.stretches)
	last := &s.stretches[count-1]

	if !last.marked && s.traced < count && last.leads(next, next.first.Since(last.end)) {
		last.add(next.last)

		return true
	}

	if count == maxStretches {
		return false
	}

	// A block that ends at the length in STREAMINFO can be the last one of the stream.
	if !s.within.Confirmed(last.end.Sample) {
		last.yield(next)
	}

	s.stretches = append(s.stretches, *next)

	return true
}

// cut makes the last stretch go up to the limit when what comes after it is not told apart.
//
// The stream itself goes on after foreign frames, since those say nothing about what comes after them. It also goes on
// after frames past a limit that the length in STREAMINFO confirms. A stretch that ends at that length keeps its end,
// unless the limit is there too.
func (s *survey) cut() {
	if !s.crowded {
		return
	}

	at, limit := len(s.stretches)-1, s.within.Limit
	last := &s.stretches[at]

	if s.completes(last, nil) && !s.within.Confirmed(limit.Sample) {
		return
	}

	index, moves := last.origin, limit.Sample >= last.end.Sample

	if !s.owns(index) || !moves && s.within.Confirmed(limit.Sample) {
		index, moves = 0, true
	}

	if moves {
		// The bytes up to the limit are taken to hold as much of the FLAC stream as all those before them.
		start := s.stretches[0].first.Place
		share := float64(last.end.Since(start)) / float64(max(last.end.Offset-start.Offset, 1))

		limit.Stream = last.end.Stream + int64(share*float64(limit.Offset-last.end.Offset))
		last.end, last.next = limit, limit.Sample
	}

	s.assign(at, index)
}

// end returns the stretch that the stream ends with.
//
// It is the last one with the highest number, unless the length in STREAMINFO confirms the end of another one.
//
// Returns:
//   - *stretch: the stretch.
func (s *survey) end() *stretch {
	if row := s.completed(); row != nil {
		return row
	}

	highest := &s.stretches[s.origins[0].top]

	for index, each := range s.origins {
		if top := &s.stretches[each.top]; top.end.Sample > highest.end.Sample && s.owns(index) {
			highest = top
		}
	}

	return highest
}
