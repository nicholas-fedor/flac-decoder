// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"context"
	"errors"
	"sort"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// Limits of the frames that are read to find out what the coded numbers count.
const (
	// maxSettling is the most frames that are decoded after the first one of the stream. With no frame missing, two
	// always show it.
	maxSettling = 2
	// maxHeaders is the most headers that are read after any other frame. Without a limit, a crafted file could make
	// a search read thousands of headers for each frame.
	maxHeaders = 8
)

// FindLast moves to the last frame in the file, and sets the limit of the stream after it.
//
// The numbers show the way there, so it first finds out what they count. In an Ogg file, it looks no further than the
// pages of the stream. The source keeps to those until [source.Source.Release].
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) FindLast(ctx context.Context) error {
	w.Source.Confine(w.first)

	w.Position.Limit = timeline.Place{Offset: w.Source.Size(), Sample: timeline.Unknown, Stream: 0}

	for met := 0; met < maxSettling && !w.Position.Settled; met++ {
		err := w.Next(ctx, source.NoLimit)
		if err != nil {
			return err
		}
	}

	// The stream can go on after a frame of another format, unless that one starts another stream. The number 0 shows
	// that without a STREAMINFO.
	open := w.ChangedFormat() && w.other.header.Number > 0 && !w.restarts(&w.other.onward, w.other.header)

	// A stream that ends first has no other frame that shows it. Those of the next one count something of their own.
	if w.end != nil && !open {
		w.Position.Settled = true
	}

	_, err := w.Locate(ctx, timeline.Unknown)
	if err != nil {
		return err
	}

	// A search has no use for what comes after the last frame.
	w.Position.Limit = w.Past()

	return nil
}

// Locate moves to a sample by what is known of the file, or to the end when the stream ends before it. It goes back to
// the format that the walker has started with.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether the place is right as far as the walker can tell. It is false when the numbers of the frames on the
//     way do not fit together and the walker has no parts of the file to keep to. The counts then stay as they were.
//   - error: a read or seek error, or the context's error.
func (w *Walker) Locate(ctx context.Context, sample int64) (bool, error) {
	var err error

	w.reopen()

	stats, followed := w.Stats, w.Position.Followed
	within, fits := w.Position.PartOf(w.Parts, sample), true

	if sample >= within.Low.Sample {
		fits, err = w.approach(ctx, sample, within)
	} else {
		err = w.bridge(ctx, within)
	}

	if err != nil {
		return false, err
	}

	err = w.advance(ctx, sample)
	if err != nil {
		return false, err
	}

	err = w.passForeign(ctx, sample, stats)
	if err != nil {
		return false, err
	}

	fits = fits && !w.doubtful() || len(w.Parts) > 0
	if !fits {
		w.Stats, w.Position.Followed = stats, followed
	}

	return fits, nil
}

// MoveTo moves to a place in the file and forgets what was decoded.
//
// Parameters:
//   - to: the place.
func (w *Walker) MoveTo(to timeline.Place) {
	w.Source.MoveTo(to)
	w.Position.MoveTo(to.Sample)
	w.Block.Drop()

	w.current, w.size, w.resynced = to.Offset, 0, false
	w.stream, w.coded = to.Stream, 0
	w.end, w.other = nil, nil

	// A move can lead back from another stream.
	w.implied = w.streamInfo

	// Work done elsewhere in the file must not cost a frame here.
	w.waste = 0
}

// Probe decodes the first whole frame that starts between two offsets.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - timeline.Place: where the frame starts, or a place after every other one when there is none.
//   - error: a read or seek error, or the context's error.
func (w *Walker) Probe(ctx context.Context, from, until int64) (timeline.Place, error) {
	w.MoveTo(timeline.Place{Offset: from, Sample: timeline.Unknown, Stream: 0})

	err := w.Next(ctx, until)

	return w.Here(), err
}

// Recount returns the frame decoded last, with the index of its first sample.
//
// The bytes after the frame mostly stay unused, so the next search needs no move in the file. Only a marker or a page
// before the next header makes this use them.
//
// The frame can be one of another stream, whose numbers count something else. Two headers in a row show what
// they count. The first one is the frame's own, unless the header after it is damaged.
//
// Parameters:
//   - ctx: cancels the search for the headers.
//
// Returns:
//   - timeline.Frame: the frame.
//   - error: a read or seek error, or the context's error.
func (w *Walker) Recount(ctx context.Context) (timeline.Frame, error) {
	own := w.Position
	found := w.Frame()
	until := w.Source.Place().Offset + timeline.Reach(w.size)

	next, at, err := w.Source.HeaderAfter(0, until)
	if errors.Is(err, source.ErrMarker) {
		// The search goes on after a marker that starts no other stream.
		at = 0

		next, err = w.NextHeader(ctx, until)
	}

	for met := 1; err == nil; met++ {
		inRow := own.Settle(next)

		found.Place = found.Counted(own.Step)

		if met == maxHeaders || inRow {
			return found, nil
		}

		own.Last = next

		next, at, err = w.Source.HeaderAfter(at+1, until)
	}

	if errors.Is(err, source.ErrRead) || errors.Is(err, ctx.Err()) {
		return found, err
	}

	// The last frame of a stream has no header after it.
	return found, nil
}

// approach moves to a whole frame, or to the start of a part of the file, a little before a sample. The walker can
// already have decoded the frame.
//
// The bytes left to search get fewer with every probe, so the search ends whatever the numbers in
// the frames say.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//   - within: the part to search.
//
// Returns:
//   - bool: whether the indexes that the search has met go up with the offsets.
//   - error: a read or seek error, or the context's error.
func (w *Walker) approach(ctx context.Context, sample int64, within timeline.Part) (bool, error) {
	left := timeline.NewSearch(within, w.largest)
	stands := false

	// The sample lies on one side of the frame decoded last. Where the numbers are broken before that frame, the
	// sample can lie on both sides.
	if here := w.Here(); within.Holds(here) && !w.Position.Broken {
		left.Narrow(sample, here.Offset, here)

		// A sample after that frame needs no way back to it.
		stands = left.Low == here && w.Position.Next <= sample && !w.atLimit()
	}

	at := w.seekPoint(sample)
	if at <= left.Low.Offset || at >= left.High.Offset {
		at = left.Aim(sample)
	}

	for at > left.Low.Offset {
		found, err := w.Probe(ctx, at, left.High.Offset)
		if err != nil {
			return false, err
		}

		left.Narrow(sample, at, found)

		stands = left.Low == found
		at = left.Aim(sample)
	}

	// The walker mostly stands after the frame to go on from.
	if !stands {
		w.MoveTo(left.Low)
	}

	return !left.Broken, nil
}

// atLimit reports whether the walker has moved past the stream that the file starts with.
//
// The index alone does not show it, since the stream can repeat its last frames.
//
// Returns:
//   - bool: whether it has.
func (w *Walker) atLimit() bool {
	end := w.Past()

	return end.Sample >= w.Position.Limit.Sample && end.Offset >= w.Position.Limit.Offset
}

// bridge moves to the first frame of a part from the frame before it. The silence for the samples that the stream lacks
// between the two then comes first.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - within: the part.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) bridge(ctx context.Context, within timeline.Part) error {
	// Without a frame before the part, the walker decodes the first one with the silence before it.
	if within.Before.Offset >= within.Low.Offset {
		w.MoveTo(within.Before)

		return nil
	}

	err := w.standAt(ctx, within.Before)
	if err != nil {
		return err
	}

	// The frame before the gap can have a higher index than the sample.
	for w.end == nil && w.current < within.Low.Offset {
		err = w.Next(ctx, source.NoLimit)
		if err != nil {
			return err
		}
	}

	// The bytes passed over come before the frame, which Read still gives.
	if w.resynced {
		w.Stats.Resyncs++
	}

	return nil
}

// doubtful reports whether the way since the last move can have led into foreign frames, or into silence in place of
// frames that come later. The numbers have jumped there, or the last block has a size that the stream does not have.
//
// Returns:
//   - bool: whether it can.
func (w *Walker) doubtful() bool {
	return w.Position.Broken || w.odd()
}

// odd reports whether the frame decoded last cannot be one of the stream by the size of its block. Where the numbers
// count frames, only the last block of a stream has another size than the others.
//
// Returns:
//   - bool: whether it cannot.
func (w *Walker) odd() bool {
	last := w.Position.Last
	size := int64(last.BlockSize)

	return size > 0 && size != w.Position.Step.Unit(last) && w.Past().Offset < w.Position.Limit.Offset
}

// passed reports whether the walker has moved past a sample, or past the stream that the file starts with.
//
// Foreign frames can have a higher index than the end of the stream. The index alone does not show that end.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether it has.
func (w *Walker) passed(sample int64) bool {
	return w.atLimit() || w.Position.Next > sample && sample != w.Position.Limit.Sample
}

// standAt decodes a frame, or a whole one before it when that frame is damaged. How much silence a gap gives depends on
// all that comes after the last whole frame, so a decode that starts inside the damage would change it.
//
// Parameters:
//   - ctx: cancels the search for the whole frame.
//   - at: where the frame starts. It comes after the first frame of the stream, which is whole.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) standAt(ctx context.Context, at timeline.Place) error {
	for back := int64(0); ; back += max(back, timeline.Reach(w.largest)) {
		from := max(at.Offset-back, w.first)

		found, err := w.Probe(ctx, from, at.Offset+1)
		if err != nil || from == w.first || found != timeline.Nowhere() {
			return err
		}
	}
}

// seekPoint returns where to look for a sample by the seek table. That is a little before its offset if each
// sample between the two points around it took the same number of bytes, but not before the first of them.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - int64: the offset in the file, or 0 when the table does not say.
func (w *Walker) seekPoint(sample int64) int64 {
	// The points of a damaged table can be in any order. The search then gives any of them.
	after := sort.Search(len(w.seekTable), func(at int) bool { return w.seekTable[at].Sample > sample })

	// The end of the file is a better guide to the end of the audio than the last point.
	if after == 0 || sample >= w.Position.Limit.Sample {
		return 0
	}

	point := w.seekTable[after-1]
	low, high := timeline.Place{Offset: w.first + point.Offset, Sample: point.Sample, Stream: 0}, w.Position.Limit

	if after < len(w.seekTable) {
		high = timeline.Place{Offset: w.first + w.seekTable[after].Offset, Sample: w.seekTable[after].Sample, Stream: 0}
	}

	return max(low.Offset, low.Estimate(high, sample)-timeline.Reach(w.largest))
}
