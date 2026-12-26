// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// outweigh is how many times the bytes of foreign frames those of a stream have to take to tell the two apart. Foreign
// frames are few beside a stream.
const outweigh = 4

// completed returns the stretch that the stream ends with, by the length in STREAMINFO.
//
// It is the last one that is not foreign. When there is no other, a foreign one counts when it can be the stream's own.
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
		case foreign == nil && s.recovers(at):
			foreign = row
		default:
		}

		next = row
	}

	return foreign
}

// completes reports whether a stretch ends at the length in STREAMINFO.
//
// The length proves nothing when the numbers go on after it without a marker, or when they count something else than
// those of the first stretch.
//
// Parameters:
//   - row: the stretch.
//   - next: the one after it, or nil when there is none.
//
// Returns:
//   - bool: whether it does.
func (s *survey) completes(row, next *stretch) bool {
	goesOn := next != nil && next.first.sample == row.next && !row.marked

	return row.end.sample == s.total && row.step == s.stretches[0].step && !goesOn
}

// exceeds reports whether a stretch goes past the length in STREAMINFO although the stream itself has not reached it.
//
// A file whose first number is not 0 can start with foreign frames. An origin that takes at least four times as many
// bytes as all that comes before it is then the stream itself.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether it does.
func (s *survey) exceeds(at int) bool {
	if s.stretches[s.origins[0].top].end.sample >= s.total || s.stretches[at].end.sample <= s.total {
		return false
	}

	var own, before int64

	for index := range s.stretches[:max(s.traced, at+1)] {
		each := &s.stretches[index]

		switch {
		case each.origin == s.stretches[at].origin:
			own += each.bytes()
		case own == 0:
			before += each.bytes()
		default:
		}
	}

	return s.stretches[0].first.header.Number == 0 || own < outweigh*before
}

// follows reports whether a stretch comes from another stream that starts after a marker.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether it does. It is false when the first frame of its origin does not have the number 0, or when the
//     stream goes on between the marker and the stretch.
func (s *survey) follows(at int) bool {
	first := s.origins[s.stretches[at].origin].first

	for index := range slices.Backward(s.stretches[:at]) {
		before := &s.stretches[index]

		if before.marked && index < first {
			return s.stretches[first].first.header.Number == 0
		}

		// The markers before a stretch of the stream belong to foreign frames.
		if before.origin == 0 {
			return false
		}
	}

	return false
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
	return needs(s.total, s.start, s.stretches[0].first.sample, sample) &&
		!slices.ContainsFunc(s.stretches[:count], func(each stretch) bool {
			return each.first.sample <= sample && sample < each.next
		})
}

// latest returns the last place where the stream can end. The first look at a few frames can have found its end among
// those that are not told apart.
//
// Parameters:
//   - limit: the end of the last frame that the survey has gone through.
//   - end: where the stream seems to end after the first look.
//
// Returns:
//   - place: the second one when it is at the length in STREAMINFO and frames before it are not told apart. Otherwise
//     it is the first one.
func (s *survey) latest(limit, end place) place {
	if s.hides(end.offset) && end.sample == s.total {
		return end
	}

	return limit
}

// outweighs reports whether the origin of a stretch takes so many bytes that the frames in its place from those before
// it are the foreign ones. What comes after the stretch does not count, and frames with the same number count once.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether it takes at least four times as many as the frames with the same numbers from the origins before
//     it.
func (s *survey) outweighs(at int) bool {
	var own, before, reached int64

	for index := range at + 1 {
		row := &s.stretches[index]
		if row.origin != s.stretches[at].origin || row.next <= reached {
			continue
		}

		from := max(row.first.sample, reached)

		own += row.share(from, row.next)

		for earlier := range at {
			if each := &s.stretches[earlier]; each.origin < row.origin {
				before += each.share(from, row.next)
			}
		}

		reached = row.next
	}

	return own >= outweigh*before
}

// recovers reports whether a foreign stretch that ends at the length in STREAMINFO can be the end of the stream itself.
//
// The frames of the stream can look foreign in these cases:
//   - None of the stretches before this one has its first frame.
//   - The file seems to start with foreign frames.
//   - Foreign frames have come right after its own and have gone past that length. The end then starts in the second
//     half of the stream.
//
// Parameters:
//   - at: the index of the stretch.
//
// Returns:
//   - bool: whether it can. It is false when another stream has started with it after a marker.
func (s *survey) recovers(at int) bool {
	if s.follows(at) {
		return false
	}

	row := &s.stretches[at]
	start := s.stretches[s.origins[row.origin].first].first.sample
	past := s.stretches[s.origins[0].top].end.sample > s.total && half*start >= s.total

	return past || s.lacks(at, row.first.sample) || s.outweighs(at)
}

// stops reports whether the stream ends with the last stretch of the survey at the length in STREAMINFO.
//
// Parameters:
//   - next: the stretch that comes after it in the file.
//
// Returns:
//   - bool: whether it does. It is also true when no other stretch can be told apart. A foreign last stretch is none of
//     the stream's when the stream goes on with the next one.
func (s *survey) stops(next *stretch) bool {
	if s.crowded {
		return true
	}

	count := len(s.stretches)
	last := &s.stretches[count-1]

	// The search for the end weighs every foreign stretch that is not it. A crafted file can have many, so the last one
	// is weighed alone first.
	if s.origins[last.origin].foreign && !s.recovers(count-1) || s.completed() != last {
		return false
	}

	// After a marker, another stream can start with a frame that the first one lacks.
	return !last.foreign || !s.lacks(count-1, next.first.sample) ||
		last.marked && s.source(count, next) == len(s.origins)
}

// arrives reports whether the stream can end before a stretch because it has come to the length in STREAMINFO.
//
// Frames that end at that length are foreign when the stream goes on with one that it still lacks.
//
// Parameters:
//   - found: the stretches before it.
//   - next: the stretch.
//
// Returns:
//   - bool: whether it can.
func (d *Decoder) arrives(found *survey, next *stretch) bool {
	count := len(found.stretches)
	last := &found.stretches[count-1]

	return found.completes(last, next) && !found.lacks(count, next.first.sample) && d.divides(last.last, next.first)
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

// ends reports whether the stream ends before a stretch.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - found: the stretches before it.
//   - next: the stretch. The decoder stands after its first frame, unless the stream ends.
//
// Returns:
//   - bool: whether it does for certain. It is also true when no other stretch can be told apart.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) ends(ctx context.Context, found *survey, next *stretch) (bool, error) {
	last := &found.stretches[len(found.stretches)-1]

	var (
		over bool
		err  error
	)

	switch {
	case found.total == 0 && d.renews(last.last, next.first) && !d.source.work.spent():
		// The rest of the file belongs to other streams then, so its headers do not matter.
		over, err = d.begins(ctx, &found.stretches[0], next.first)
	case d.arrives(found, next):
		// The frames can also be foreign because they differ from those of the stream.
		err = d.traceRest(ctx, found)
		over = err == nil && found.stops(next)
	default:
		return false, nil
	}

	if err != nil || over {
		return over, err
	}

	d.moveTo(next.first.place)

	return false, d.nextFrame(ctx, d.limit.offset)
}

// misses reports whether a frame before the limit can start another stream that Open has not found.
//
// Open can miss one, unless the length in STREAMINFO ends at the limit or the headers of all frames have shown the end.
// The number 0 still shows it, but proves nothing while Open looks for the limit.
//
// Parameters:
//   - header: the frame's header. Its number is not above that of the frame before it.
//
// Returns:
//   - bool: whether it can.
func (d *Decoder) misses(header frame.Header) bool {
	return header.Number == 0 && d.position.found > 0 && !d.surveyed && !d.confirmed(d.limit.sample)
}

// needs reports whether a stream can only reach the length in STREAMINFO with a frame at a sample.
//
// Silence stands for the frames that are missing between the start of the audio and the first one.
//
// Parameters:
//   - total: that length.
//   - start: the index of the first sample of the audio.
//   - first: the index of the first sample of the first frame.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether it does. It is false when that length is unknown.
func needs(total, start, first, sample int64) bool {
	silent := start <= sample && sample < first

	return sample < total && !silent
}
