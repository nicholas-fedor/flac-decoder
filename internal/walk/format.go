// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// change is a frame of another format that has ended the stream. It does not change.
type change struct {
	// onward is the position at that frame, with what its number shows. The position of the stream itself stays as it
	// is, since a foreign frame can be wrong about what the numbers count.
	onward timeline.Position
	// header is the header of that frame.
	header frame.Header
	// last is the header of the frame before it.
	last frame.Header
}

// state is what the walker knows of a stream where a frame of another format ends it. It does not change.
type state struct {
	// position is where it ends. It has the header of its last frame.
	position timeline.Position
	// streamInfo is its STREAMINFO, or the zero StreamInfo.
	streamInfo metadata.StreamInfo
	// info is the format of the stream.
	info Info
}

// Limits of the way past the parts in other formats that a seek meets. Those that Open misses are mostly far shorter.
const (
	// maxForeign is the most bytes of one part.
	maxForeign = 16 << 20
	// maxForeignWork is the most work on all of them, as the source counts it. It covers the bytes and the samples of
	// the longest part. Without it, a few bytes for each long silent frame could make a seek decode for minutes.
	maxForeignWork = 2 * maxForeign
	// searchWork is what the search after each part takes from that. The source does not count what its probes read. At
	// most 128 parts then fit in, however short they are.
	searchWork = maxForeignWork / 128
)

// ErrFormatChanged means that the next samples have another sample rate, number of channels or bit depth.
var ErrFormatChanged = errors.New("audio format changed")

// newChange returns the change that a frame of another format makes.
//
// Parameters:
//   - header: the frame's header.
//   - stands: the position after the frame before it.
//
// Returns:
//   - *change: the change.
//
//nolint:gocritic // The change needs a copy of the position, since the walker moves on.
func newChange(header frame.Header, stands timeline.Position) *change {
	last := stands.Last

	stands.Revise(header)
	stands.Finish()

	return &change{onward: stands, header: header, last: last}
}

// runsOn reports whether the number of the frame is the next one after the frames before it.
//
// Returns:
//   - bool: whether it is.
func (c *change) runsOn() bool {
	return c.onward.Gap(c.header) == 0
}

// ChangedFormat reports whether a frame of another format has ended the stream.
//
// Returns:
//   - bool: whether one has. It is false again after a move, and once [Walker.Read] has given [ErrFormatChanged].
func (w *Walker) ChangedFormat() bool {
	return w.other != nil
}

// countChange counts the bytes passed over right before a frame of another format. The walker does not see them again
// when it goes on with that frame.
func (w *Walker) countChange() {
	if w.ChangedFormat() && w.resynced {
		w.Stats.Resyncs++
	}
}

// fill returns the STREAMINFO that gives what the header of a frame leaves out.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - metadata.StreamInfo: that of another stream when the frame starts one, or else that of the frames before it.
func (w *Walker) fill(header frame.Header) metadata.StreamInfo {
	if w.restarts(&w.Position, header) {
		return w.Source.Declared()
	}

	return w.implied
}

// foreign reports whether the walker has come to a frame of another format that frames of the stream still follow, with
// no silence left before it. Only the known end of the stream shows that.
//
// A frame that ends right at that end has ended the stream itself.
//
// Returns:
//   - bool: whether it has.
func (w *Walker) foreign() bool {
	return w.ChangedFormat() && w.Block.Left() == 0 && w.Position.Final() && w.Past().Offset < w.Position.Limit.Offset
}

// goOn makes the walker go on with the frame of another format that has ended the stream. That frame is still unused.
//
// When the frames since the last change were foreign ones, the stream from before them goes on.
func (w *Walker) goOn() {
	met, before := w.other, w.left
	info, declared := infoOf(met.header), w.Source.Declared()

	w.left = &state{info: w.info, streamInfo: w.streamInfo, position: w.Position}
	w.left.position.Last = met.last

	if w.opened == nil {
		w.opened = w.left
	}

	w.Position = met.onward

	switch {
	case before != nil && before.info == info && before.resumes(met.header, &met.onward):
		w.streamInfo, w.Position = before.streamInfo, before.position
	case w.restarts(&met.onward, met.header):
		w.streamInfo = declared
	default:
	}

	w.info = info
	w.Position.Change(met.header, declared)

	w.end, w.other = nil, nil

	// The walker stands before that frame, as after a move.
	w.size, w.coded = 0, 0
}

// nextChange moves to the next frame of another format.
//
// Parameters:
//   - ctx: cancels the search.
//   - until: the offset in the file before which the frame has to start.
//   - most: the count of the work on the source at which the search gives up.
//
// Returns:
//   - bool: whether it has found one.
//   - error: a read or seek error, or the context's error.
func (w *Walker) nextChange(ctx context.Context, until, most int64) (bool, error) {
	// A search with a limit of its own does not note the STREAMINFO of a part.
	w.Source.StopAt(until)
	defer w.Source.StopAt(source.NoLimit)

	for w.end == nil && w.Source.Work.Done < most {
		err := w.Next(ctx, source.NoLimit)
		if err != nil {
			return false, err
		}
	}

	return w.ChangedFormat(), nil
}

// passForeign goes on to a sample past frames of another format, as playing does. When the sample does not come after
// them in the stream, the walker stays before them. It does nothing when no such frame stops the walker.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//   - stats: the counts from before the move, which leave out what it passes over.
//
// Returns:
//   - error: a read or seek error, or the context's error. The walker is then somewhere on the way.
func (w *Walker) passForeign(ctx context.Context, sample int64, stats Stats) error {
	most := w.Source.Work.Done + maxForeignWork

	for w.foreign() {
		before, mark := *w, w.Source.Mark()

		// A jump before these frames says nothing about what comes after them.
		w.Position.Broken = false

		arrived := false

		onward, err := w.passPart(ctx, most)
		if err == nil && onward != timeline.Nowhere() {
			w.Stats = stats

			arrived, err = w.continueTo(ctx, sample, onward)
		}

		if err != nil {
			return err
		}

		if !arrived {
			*w = before

			w.Source.Return(mark)

			return nil
		}

		w.Position.Broken = before.Position.Broken

		most -= searchWork
	}

	return nil
}

// continueTo goes on to a sample from the first frame of the stream after foreign ones. It stops at the next foreign
// frames when those come first.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample.
//   - onward: where that frame starts.
//
// Returns:
//   - bool: whether it gets there with nothing on the way that casts doubt on the frames.
//   - error: a read or seek error, or the context's error.
func (w *Walker) continueTo(ctx context.Context, sample int64, onward timeline.Place) (bool, error) {
	// The walker is in the stream that it has started with, as if it had met no other format.
	w.opened, w.left, w.implied = nil, nil, w.streamInfo

	fits := true

	// A sample before that frame is in the silence for the missing ones.
	if sample >= onward.Sample {
		var err error

		w.MoveTo(onward)

		fits, err = w.approach(ctx, sample, timeline.Part{Low: onward, High: w.Position.Limit, Before: onward})
		if err != nil {
			return false, err
		}
	}

	err := w.advance(ctx, sample)
	if err != nil {
		return false, err
	}

	// The next foreign frames can come before the sample, but not after it.
	arrived := w.Index() == sample || w.foreign() && w.Index() < sample

	return arrived && fits && !w.doubtful(), nil
}

// passPart moves past the frames of other formats that have ended the stream, to the next frame of its own.
//
// Parameters:
//   - ctx: cancels the search.
//   - most: the count of the work on the source at which it gives up.
//
// Returns:
//   - timeline.Place: where that frame starts, or a place after every other one when the stream does not clearly go on
//     within 16 MiB and before its known end.
//   - error: a read or seek error, or the context's error.
func (w *Walker) passPart(ctx context.Context, most int64) (timeline.Place, error) {
	from := w.stream
	until := min(w.Position.Limit.Offset, w.current+maxForeign)
	runs := w.other.runsOn()

	w.goOn()

	own := w.left

	for {
		changed, err := w.nextChange(ctx, until, most)
		if err != nil || !changed {
			return timeline.Nowhere(), err
		}

		runs = runs && w.other.runsOn() && !w.Position.Broken

		if infoOf(w.other.header) == own.info {
			break
		}

		w.goOn()
	}

	if !runs && !own.regains(w.other, w.stream-from, w.coded) {
		return timeline.Nowhere(), nil
	}

	header := w.other.header

	w.left = own
	w.goOn()

	// Silence for damaged frames of the part is not in the stream.
	w.Block.Drop()

	return timeline.Place{Offset: w.current, Sample: w.Position.Step.First(header), Stream: w.stream}, nil
}

// reopen goes back to the stream that the walker has started with, and to the start of its audio. It does nothing while
// the walker has met no other format.
func (w *Walker) reopen() {
	if w.opened == nil {
		return
	}

	w.info, w.streamInfo, w.Position = w.opened.info, w.opened.streamInfo, w.opened.position
	w.opened, w.left = nil, nil

	// The frame decoded last can be one of another format.
	w.MoveTo(w.Position.Start)
}

// restarts reports whether a frame starts another stream that has a STREAMINFO.
//
// Parameters:
//   - stands: the position before the frame.
//   - header: the frame's header.
//
// Returns:
//   - bool: whether one has come right before the frame and the number goes back.
func (w *Walker) restarts(stands *timeline.Position, header frame.Header) bool {
	return w.Source.Declared().Channels > 0 && stands.Gap(header) < 0
}

// regains reports whether the stream goes on with a frame after foreign ones, and the bytes in between can have held
// the frames that it lacks there.
//
// Parameters:
//   - met: the change back to the format of the stream.
//   - lost: the number of bytes between its frames.
//   - size: the size of the frame after them in bytes.
//
// Returns:
//   - bool: whether it does.
func (s *state) regains(met *change, lost, size int64) bool {
	last, missing := s.position.Last, s.position.Gap(met.header)

	if !s.resumes(met.header, &met.onward) {
		return false
	}

	// Without a frame of the stream since the last part, nothing shows how much the bytes can hold.
	return missing == 0 || last.BlockSize > 0 && s.position.Step.Accounts(last, missing, lost, size)
}

// resumes reports whether the stream goes on with a frame that comes after another stream. The frame belongs to the one
// that lacks fewer samples before it, or to this stream when both lack the same.
//
// Parameters:
//   - header: the frame's header.
//   - other: the position at the end of the other stream.
//
// Returns:
//   - bool: whether it does.
func (s *state) resumes(header frame.Header, other *timeline.Position) bool {
	own, others := s.position.Gap(header), other.Gap(header)

	return own >= 0 && (others < 0 || own <= others)
}
