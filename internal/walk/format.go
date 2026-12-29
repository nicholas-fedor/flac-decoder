// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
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
