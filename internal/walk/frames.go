// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"cmp"
	"context"
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
)

// Next decodes the next whole frame into the block, with silence for the samples that the stream
// lacks before it.
//
// Bytes that are not a whole frame are passed over. When no whole frame is left, the stream ends and
// the block holds only the silence for damaged frames. It also ends at a marker where a search stops at one, unless
// STREAMINFO has a length. The block then holds only that silence too, and the next call goes on after the marker.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - until: the offset in the file before which the frame has to start, or [source.NoLimit].
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) Next(ctx context.Context, until int64) error {
	w.Block.Drop()

	w.resynced = false

	end := io.EOF

	for w.end == nil {
		header, err := w.NextHeader(ctx, until)
		if err == nil {
			err = w.decodeFrame(header)
		}

		switch {
		case err == nil:
			w.accept(header)

			return nil
		case errors.Is(err, source.ErrRead):
			// A stream can fail with the errors that mark its end below.
			return err
		case errors.Is(err, io.EOF):
			w.finish(end)

			return nil
		case errors.Is(err, source.ErrMarker):
			w.finish(source.ErrMarker)

			return nil
		case errors.Is(err, io.ErrUnexpectedEOF):
			end = io.ErrUnexpectedEOF
		case !errors.Is(err, errDamaged):
			return err
		default:
		}

		w.Source.Pass(1)
	}

	return nil
}

// NextHeader moves to the next frame header. It passes over a marker that starts no other stream, and over every other
// one from there to the next whole frame.
//
// Parameters:
//   - ctx: cancels the search.
//   - until: the offset in the file before which the header has to start, or [source.NoLimit].
//
// Returns:
//   - frame.Header: the header, with what it leaves to STREAMINFO.
//   - error: [io.EOF] when no header is left, [io.ErrUnexpectedEOF] when the stream ends inside one, an error for the
//     marker of another stream, a read or seek error, or the context's error.
func (w *Walker) NextHeader(ctx context.Context, until int64) (frame.Header, error) {
	header, err := w.Source.FindHeader(ctx, until)

	if errors.Is(err, source.ErrMarker) {
		harmless, failure := w.harmless()
		if failure != nil {
			return header, failure
		}

		if !harmless {
			return header, err
		}

		w.Source.PassMarker()

		header, err = w.Source.FindHeader(ctx, until)
	}

	if err != nil {
		return header, err
	}

	header.SampleRate = cmp.Or(header.SampleRate, w.streamInfo.SampleRate)
	header.BitDepth = cmp.Or(header.BitDepth, w.streamInfo.BitDepth)

	return header, nil
}

// Read decodes the next samples into dst, with whole groups of one sample for each channel.
//
// Parameters:
//   - dst: where the samples go. It needs room for one group.
//
// Returns:
//   - int: the number of samples decoded, counting every channel. It is below the room for whole groups only when the
//     stream ends or a read fails.
//   - error: how the stream ended when no sample is left, [io.ErrShortBuffer] when dst is too small for a group, or a
//     read error, after which the next call goes on from the same place.
func (w *Walker) Read(dst []int32) (int, error) {
	channels := w.info.Channels
	if len(dst) < channels {
		return 0, io.ErrShortBuffer
	}

	decoded := 0

	for len(dst)-decoded >= channels {
		if w.Block.Left() == 0 {
			err := w.advance(context.Background(), -1)
			if err != nil {
				return decoded, err
			}

			if w.Block.Left() == 0 {
				break
			}
		}

		decoded += w.Block.Interleave(dst[decoded:], channels)
	}

	if decoded == 0 {
		return 0, w.end
	}

	return decoded, nil
}

// accept takes the frame in the block as the next one of the stream, and moves past it.
//
// A frame whose audio differs in kind from that of the frames before it ends the stream. When the index
// goes back, the frame can start another stream. The walker then stays before the frame and gives only
// silence, for the damaged frames before it. It takes the frame when it decodes it again.
//
// Parameters:
//   - header: the frame's header.
func (w *Walker) accept(header frame.Header) {
	info := infoOf(header)

	w.Source.FoundFrame()

	if w.info.Channels == 0 {
		w.info = info
	}

	if info == w.info && w.Position.Step.Restarts(w.Position.Last, header) {
		w.Block.Drop()

		w.Block.Silence = w.Position.StepBack(header, w.Past().Offset)

		return
	}

	// Bytes used since the frame before this one, or since a move, were not a whole frame.
	start, coded := w.Source.Place(), w.coded
	lost := start.Since(w.Past())

	w.resynced = lost > 0
	w.current, w.stream = start.Offset, start.Stream

	w.Source.Pass(w.reader.Offset())

	w.size, w.coded = w.Source.End().Offset-w.current, int64(w.reader.Offset())

	if info != w.info {
		w.end, w.changed = io.EOF, true
		w.silenceRest()

		return
	}

	if w.Position.Step == 0 {
		w.Position.Guess(header, w.streamInfo)
	}

	// The metadata before the first frame holds none of the missing ones.
	if w.Position.Starting() {
		lost = start.Stream
	}

	// The missing frames can be as small as either of the two around them.
	w.Block.Silence = w.Position.Pass(header, lost, min(cmp.Or(coded, w.coded), w.coded))
}

// advance moves to the next samples that Read gives and leaves out those before an index. No samples are
// left when the stream has ended, or when the index is the end of the stream that the file starts with.
//
// Parameters:
//   - ctx: cancels the search for the next frame.
//   - from: the index, or -1 to leave out nothing.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) advance(ctx context.Context, from int64) error {
	resynced := false

	for w.Block.Left() == 0 || !w.passed(from) {
		err := w.Next(ctx, source.NoLimit)
		if err != nil || w.end != nil && w.Block.Left() == 0 {
			return err
		}

		resynced = w.resynced
	}

	w.Block.Skip(max(from-w.Index(), 0))

	w.Stats.Silenced += w.Block.Silence

	if w.Block.HasFrame() {
		w.Stats.Frames++
	}

	// The bytes passed over come before the frame, or before the silence for them. An index after both leaves
	// them out.
	if resynced && w.Index()+w.Block.Silence > from {
		w.Stats.Resyncs++
	}

	return nil
}

// finish ends the stream, after silence for the damaged frames that no whole frame follows. At a marker, it gives only
// that silence when STREAMINFO has a length.
//
// Parameters:
//   - end: [io.EOF], [io.ErrUnexpectedEOF] when the stream ends inside a frame, or an error for the marker of another
//     stream.
func (w *Walker) finish(end error) {
	w.silenceRest()

	// Foreign frames can bring a marker. It shows the end of the stream only when that is not at the length in
	// STREAMINFO.
	if errors.Is(end, source.ErrMarker) && w.Position.Total > 0 {
		w.Source.PassMarker()

		return
	}

	// Only the length in STREAMINFO shows that a stream was cut between two frames. It says nothing of
	// a stream whose numbers start again.
	if !w.Position.Followed && w.Position.Next < w.streamInfo.Samples {
		end = io.ErrUnexpectedEOF
	}

	w.end = end
}

// harmless reports whether the marker that the unused bytes start with starts no other stream.
//
// None starts where the pages of an Ogg file show that the stream goes on after the last frame. A marker with the
// STREAMINFO of the stream itself after it is a copy. It can follow a part of the stream, as where a download has
// started again.
//
// Returns:
//   - bool: whether it starts none. It is false when the stream ends inside the block.
//   - error: a read error.
func (w *Walker) harmless() (bool, error) {
	// While the search looks for the start of the stream, it has none that goes on or that a marker can copy.
	if !w.Described() {
		return false, nil
	}

	// Right after a move, the walker has no such frame.
	if w.size > 0 && w.Source.Joins(w.current, w.Source.Place().Offset) {
		return true, nil
	}

	return w.Source.CopiesStart(w.streamInfo)
}

// silenceRest replaces the block with silence for the damaged frames that no whole frame of the stream
// follows.
func (w *Walker) silenceRest() {
	w.Block.Drop()

	w.Block.Silence = w.Position.Finish()
}
