// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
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

// compare compares the frames of a stretch with those that have the same numbers in an earlier one. The numbers of both
// have to count the same.
//
// The first eight frames decide, unless two streams can share them. The last eight that both have then count too. Audio
// of the first stream that ends at the length in STREAMINFO needs no more proof.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - found: the survey.
//   - row: the stretch.
//   - before: the earlier one.
//
// Returns:
//   - likeness: what the frames show.
//   - error: a read or seek error, or the context's error.
func (e explorer) compare(ctx context.Context, found *survey, row, before *stretch) (likeness, error) {
	shown, err := e.compareFirst(ctx, row, before)

	// Two streams can start with the same music, and stretches after such a start can go on with it. The two can have
	// the same silence anywhere.
	starts := row.first.Header.Number == 0
	proven := before.origin == 0 && found.within.Confirmed(row.end.Sample)
	shared := shown == likenessSame && !proven && (starts || found.startsAgain())

	if err != nil || shown != likenessSilent && !shared {
		return shown, err
	}

	end, err := e.compareLast(ctx, row, before)

	shown = max(shown, end)
	if starts && shown == likenessSame {
		shown = likenessStart
	}

	return shown, err
}

// compareFirst compares the first eight frames of the one of two stretches that has the higher first number with those
// that have the same numbers in the other one.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - one: a stretch.
//   - other: another one.
//
// Returns:
//   - likeness: what they show.
//   - error: a read or seek error, or the context's error.
func (e explorer) compareFirst(ctx context.Context, one, other *stretch) (likeness, error) {
	early, late := one, other
	if one.first.Sample > other.first.Sample {
		early, late = other, one
	}

	imprints, err := e.recordFirst(ctx, late)
	if err != nil {
		return likenessNone, err
	}

	shown, err := e.resemble(ctx, early.scope(&e.walk.Position.Scope), imprints)
	if err != nil || shown != likenessNone || e.walk.End() != nil || e.walk.Here().Sample >= late.next {
		return shown, err
	}

	// Damage can have taken all of those from the other one. Its next frames can still be in both.
	imprints, err = e.record(ctx, early, e.walk.Here().Sample)
	if err != nil {
		return likenessNone, err
	}

	shown, err = e.resemble(ctx, late.scope(&e.walk.Position.Scope), imprints)

	// Foreign frames can have joined that one after the damage, so a difference proves nothing.
	if shown == likenessOther {
		shown = likenessNone
	}

	return shown, err
}

// compareLast compares the last eight frames that two stretches have with the same numbers.
//
// Damage can have taken all of those from one of the two. The comparison then starts further back, twice as far each
// time.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - one: a stretch.
//   - other: another one.
//
// Returns:
//   - likeness: what they show.
//   - error: a read or seek error, or the context's error.
func (e explorer) compareLast(ctx context.Context, one, other *stretch) (likeness, error) {
	first, until := max(one.first.Sample, other.first.Sample), min(one.next, other.next)

	for back := maxCompared * other.step.Unit(other.last.Header); !e.walk.Source.Work.Spent(); back *= 2 {
		sample := max(until-back, first)

		imprints, err := e.record(ctx, other, sample)
		if err != nil {
			return likenessNone, err
		}

		shown, err := e.resemble(ctx, one.scope(&e.walk.Position.Scope), imprints)
		if err != nil || shown != likenessNone || sample == first {
			return shown, err
		}
	}

	return likenessNone, nil
}

// imprint returns the imprint of the frame decoded last.
//
// Returns:
//   - imprint: that one.
func (e explorer) imprint() imprint {
	return imprint{header: e.walk.Position.Last, crc: e.walk.Block.Checksum(), silent: e.walk.Block.Silent()}
}

// match compares the frames of a stretch with those that earlier ones have with the same numbers.
//
// Beyond the limits of the comparisons, it takes the stretch and those after it out of the survey.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - found: the survey.
//   - at: the index of the stretch.
//
// Returns:
//   - []likeness: what the frames of each origin show.
//   - error: a read or seek error, or the context's error.
func (e explorer) match(ctx context.Context, found *survey, at int) ([]likeness, error) {
	next, shown := &found.stretches[at], slices.Repeat([]likeness{likenessNone}, len(found.origins))

	for before := range at {
		other := &found.stretches[before]
		known := shown[other.origin]

		switch {
		case known >= likenessSame || known > likenessNone && found.covered(at, before):
			// Frames that two streams can share leave the question open for a stretch that shares others.
			continue
		case other.step != next.step:
			// Frames whose numbers count something else differ without a look at them.
			shown[other.origin] = likenessOther

			continue
		case !next.meets(other):
			continue
		case found.compared == maxComparisons, e.walk.Source.Work.Spent():
			found.stretches, found.crowded = found.stretches[:at], true

			return shown, nil
		default:
		}

		now, err := e.compare(ctx, found, next, other)
		if err != nil {
			return nil, err
		}

		found.compared++

		shown[other.origin] = max(known, now)
	}

	return shown, nil
}

// record returns the imprints of some frames of a stretch.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - row: the stretch.
//   - sample: the index of the first sample of the first one.
//
// Returns:
//   - []imprint: those of the first eight whole frames from there on.
//   - error: a read or seek error, or the context's error.
func (e explorer) record(ctx context.Context, row *stretch, sample int64) ([]imprint, error) {
	err := e.walk.Enter(ctx, row.scope(&e.walk.Position.Scope), sample)
	if err != nil {
		return nil, err
	}

	_, err = e.walk.Reach(ctx, sample)

	imprints := make([]imprint, 0, maxCompared)

	for err == nil && e.walk.End() == nil {
		imprints = append(imprints, e.imprint())
		if len(imprints) == maxCompared {
			break
		}

		// No whole frame comes after the limit, and what does come can be long.
		err = e.walk.Next(ctx, e.walk.Position.Limit.Offset)
	}

	return imprints, err
}

// recordFirst returns the imprints of the first frames of a stretch. It decodes them only once.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - row: the stretch, which keeps the imprints.
//
// Returns:
//   - []imprint: those of its first eight whole frames.
//   - error: a read or seek error, or the context's error.
func (e explorer) recordFirst(ctx context.Context, row *stretch) ([]imprint, error) {
	if len(row.imprints) > 0 {
		return row.imprints, nil
	}

	imprints, err := e.record(ctx, row, row.first.Sample)
	if err != nil {
		return nil, err
	}

	row.imprints = imprints

	return imprints, nil
}

// resemble compares some frames with those that have the same numbers in a stretch.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - within: the scope of the stretch.
//   - imprints: those of the frames, in their order.
//
// Returns:
//   - likeness: what they show. When the stretch has none of them, the walker stands after its next whole frame, or
//     the stretch has ended.
//   - error: a read or seek error, or the context's error.
func (e explorer) resemble(ctx context.Context, within timeline.Scope, imprints []imprint) (likeness, error) {
	shown := likenessNone

	for at, wanted := range imprints {
		sample := within.Found.First(wanted.header)

		if at == 0 {
			err := e.walk.Enter(ctx, within, sample)
			if err != nil {
				return shown, err
			}
		}

		found, err := e.walk.Reach(ctx, sample)

		switch {
		case err != nil:
			return shown, err
		case !found:
		case wanted != e.imprint():
			return likenessOther, nil
		case wanted.silent:
			shown = max(shown, likenessSilent)
		default:
			shown = likenessSame
		}
	}

	return shown, nil
}
