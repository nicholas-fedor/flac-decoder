// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"slices"
)

// claims reports whether the frames show nothing that speaks against an origin as the stream itself, which jumps to it
// over a part that the file lacks.
//
// Parameters:
//   - index: the index of the origin.
//
// Returns:
//   - bool: whether they show nothing. The length in STREAMINFO does not count.
func (s *survey) claims(index int) bool {
	jumped := &s.origins[index]

	// The stretches of an origin that has become one with another belong to that one.
	merged := s.stretches[jumped.first].origin != index
	if merged || jumped.foreign || s.overtaken(jumped) {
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

// buries reports whether another stream can start inside the pages of the first one in an Ogg file. Damage has then
// hidden its first page, so its pages look like more of the first stream.
//
// Parameters:
//   - found: the survey.
//
// Returns:
//   - bool: whether a frame there has the number 0 and is not one that the first stream repeats.
func (e explorer) buries(found *survey) bool {
	for index := 1; index < len(found.stretches); index++ {
		each, before := &found.stretches[index], &found.stretches[index-1]

		again := each.first.Header.Number == 0 && each.origin > 0
		if again && e.walk.Source.Joins(before.last.Offset, each.first.Offset) {
			return true
		}
	}

	return false
}

// continues reports whether the stream itself goes on after a stretch, so that no other one starts there for good.
//
// It does when it starts again before any frames that it can only have jumped to. Otherwise the first of its later
// stretches that gets past the numbers before that place decides. It has an origin that the stream has had by then. One
// that starts at number 0 can be another stream, since two streams can start with the same silence.
//
// Parameters:
//   - at: the index of the stretch.
//   - owned: whether each origin can be the stream itself.
//
// Returns:
//   - bool: whether it goes on.
func (s *survey) continues(at int, owned []bool) bool {
	last, later, jumped := s.reached(at, owned), s.stretches[at+1:], false

	for index := range later {
		each := &later[index]

		switch {
		case !owned[each.origin]:
		case s.origins[each.origin].first > at:
			// Another stream that lacks its first frames looks the same.
			jumped = true
		case each.restarted && !jumped:
			return true
		case each.next <= last.next:
		case each.first.Sample <= last.next:
			return each.first.Header.Number > 0
		default:
			return s.replaced(last, later[:index], each, owned)
		}
	}

	return false
}

// overtaken reports whether foreign frames before an origin have gone past the place that the stream had come to. They
// are then those of another stream, which has started there.
//
// Parameters:
//   - jumped: the origin.
//
// Returns:
//   - bool: whether some have.
func (s *survey) overtaken(jumped *origin) bool {
	return slices.ContainsFunc(s.stretches[:jumped.first], func(each stretch) bool {
		return s.origins[each.origin].foreign && each.next > jumped.since
	})
}

// owns reports whether an origin can be the stream itself.
//
// Parameters:
//   - index: the index of the origin.
//
// Returns:
//   - bool: whether neither the frames nor the length in STREAMINFO speak against it.
func (s *survey) owns(index int) bool {
	return !s.exceeds(s.origins[index].top) && s.claims(index)
}

// reached returns the stretch that the stream has got furthest with, up to some place in the file.
//
// Parameters:
//   - at: the index of the last stretch before that place.
//   - owned: whether each origin can be the stream itself.
//
// Returns:
//   - *stretch: the first one with the highest number.
func (s *survey) reached(at int, owned []bool) *stretch {
	last := &s.stretches[0]

	for index := range at + 1 {
		if each := &s.stretches[index]; owned[each.origin] && each.next > last.next {
			last = each
		}
	}

	return last
}

// replaced reports whether foreign frames have only taken the place of those that the stream lacks before a stretch.
//
// They have not in these cases:
//   - They take more than twice the bytes of the missing ones.
//   - A marker comes right after them.
//
// Parameters:
//   - last: the stretch that the stream had come to.
//   - others: the ones between the two.
//   - next: the stretch.
//   - owned: whether each origin can be the stream itself.
//
// Returns:
//   - bool: whether they have. Another stream has started there otherwise.
func (s *survey) replaced(last *stretch, others []stretch, next *stretch, owned []bool) bool {
	var taken int64

	for index := range others {
		if each := &others[index]; !owned[each.origin] {
			taken += each.bytes()
		}
	}

	missing := (next.first.Sample - last.next) / last.step.Unit(last.last.Header)

	return taken <= 2*missing*last.size() && (len(others) == 0 || !others[len(others)-1].marked)
}

// disproves reports whether the pages of an Ogg file show with an origin that the length in STREAMINFO is wrong.
//
// Parameters:
//   - found: the survey.
//   - index: the index of the origin.
//
// Returns:
//   - bool: whether they do. The origin then goes past that length and is the stream itself.
func (e explorer) disproves(found *survey, index int) bool {
	from := &found.origins[index]

	first := found.stretches[from.first].first

	return found.exceeds(from.top) && found.claims(index) && e.walk.Source.Joins(e.walk.First(), first.Offset)
}

// separate moves the limit to the end of the stream, once STREAMINFO is known to have no right length. It takes the
// streams that come after the first one out of the survey. The walker then stands at the start of the audio.
//
// Another stream starts after a marker or with the number 0, unless the first one goes on after that place. Frames past
// that length are another stream's too, when the first one does not go past it.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the survey.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (e explorer) separate(ctx context.Context, found *survey) error {
	owned := make([]bool, 0, len(found.origins))
	for index := range found.origins {
		owned = append(owned, found.owns(index))
	}

	for at := range len(found.stretches) - 1 {
		row := &found.stretches[at]

		if (row.marked || e.renews(row.last, found.stretches[at+1].first)) && !found.continues(at, owned) {
			// Those that are left are all told apart. They can have other origins without the ones after them.
			found.stretches, found.traced, found.crowded = found.stretches[:at+1], 0, false

			e.walk.Source.AllowWork()

			break
		}
	}

	err := e.traceRest(ctx, found)
	if err != nil {
		return err
	}

	for index := range found.origins {
		if e.disproves(found, index) {
			found.within.Total = 0
		}
	}

	found.cut()

	e.walk.Position.Surveyed = !found.crowded && !e.buries(found)

	return e.close(ctx, found)
}
