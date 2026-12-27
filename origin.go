// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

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
	from.foreign = from.foreign || next.foreign && next.first.Sample < from.since

	if next.next >= s.stretches[from.top].next {
		from.top = at
	}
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
//   - stretch: the stretch.
func (s *survey) end() stretch {
	if row := s.completed(); row != nil {
		return *row
	}

	highest := s.stretches[s.origins[0].top]

	for index, each := range s.origins {
		if top := s.stretches[each.top]; top.end.Sample > highest.end.Sample && s.owns(index) {
			highest = top
		}
	}

	return highest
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
	lower := each.first.Sample < s.stretches[came.first].first.Sample

	return index > 0 && each.origin != index && !s.origins[each.origin].foreign && lower && each.next >= came.since
}

// source finds the origin that another stretch goes on from, by its numbers and by the bytes before it.
//
// Parameters:
//   - count: the number of stretches before it.
//   - next: the other stretch.
//
// Returns:
//   - int: the index of the last origin that it can go on from, or the number of origins when there is none.
func (s *survey) source(count int, next *stretch) int {
	for index := range slices.Backward(s.stretches[:count]) {
		before := &s.stretches[index]
		if s.origins[before.origin].top != index {
			continue
		}

		// The bytes that count only get fewer below.
		lost := next.first.Since(before.end)
		if !before.leads(next, lost) {
			continue
		}

		// Bytes with frames that the origin has already hold none of the missing ones. Nor do those in which the
		// stream goes on after foreign frames. Before a marker, no frame has taken the place of a missing one, since
		// the marker can start another stream.
		for later := index + 1; later < count; later++ {
			each := &s.stretches[later]
			if s.stretches[count-1].marked || each.origin == before.origin || s.resumes(each, before.origin) {
				lost -= each.bytes()
			}
		}

		if before.leads(next, lost) {
			return before.origin
		}
	}

	return len(s.origins)
}

// trace finds the origin of a stretch, once it knows those of the stretches before it.
//
// The frames decide where another stretch has some with the same numbers. Otherwise the numbers and the bytes decide.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the survey.
//   - at: the index of the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) trace(ctx context.Context, found *survey, at int) error {
	shown, err := d.match(ctx, found, at)
	if err != nil || at == len(found.stretches) {
		return err
	}

	next, before := &found.stretches[at], &found.stretches[at-1]

	same, together := found.unite(shown)

	// After a marker, two streams can also share all the frames that are left of them.
	next.restarted = next.first.Header.Number == 0 && together > likenessSilent && !before.marked

	// The bytes of a stretch count for a new origin until an earlier one shows.
	next.origin = same

	// After a marker, a stretch past the length in STREAMINFO is one of another stream that lacks its first frames.
	if same == len(found.origins) && (!before.marked || !found.exceeds(at)) {
		same = found.source(at, next)
	}

	// No other stream starts where the pages of an Ogg file show that the stream goes on.
	next.foreign = shown[0] == likenessOther && !d.walk.Source.Joins(before.last.Offset, next.first.Offset)

	found.assign(at, same)

	found.traced++

	return nil
}

// traceRest finds the origins of the stretches that have none yet. The decoder then stands at the start of the audio.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the survey.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) traceRest(ctx context.Context, found *survey) error {
	defer d.walk.Leave(d.walk.Position)

	if found.traced == 0 {
		found.origins = []origin{{since: 0, first: 0, top: 0, foreign: false}}
		found.traced, found.compared = 1, 0
	}

	for found.traced < len(found.stretches) {
		err := d.trace(ctx, found, found.traced)
		if err != nil {
			return err
		}
	}

	return nil
}
