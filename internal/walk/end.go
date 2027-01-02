// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
)

// finish ends the stream, after silence for the damaged frames that no whole frame follows. At a marker, it gives only
// that silence when STREAMINFO has a length.
//
// Parameters:
//   - end: [io.EOF], [io.ErrUnexpectedEOF] when the stream ends inside a frame, or an error for the marker of another
//     stream.
func (w *Walker) finish(end error) {
	w.silenceRest()

	// Another stream starts before any audio. Its own STREAMINFO tells how long it is.
	if errors.Is(end, source.ErrMarker) && w.info.Channels == 0 {
		w.end = end

		return
	}

	// Foreign frames can bring a marker. It shows the end of the stream only when that is not at the length in
	// STREAMINFO.
	if errors.Is(end, source.ErrMarker) && w.Position.Total > 0 {
		w.Source.PassMarker()

		return
	}

	w.end = w.judge(end)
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
	if w.info.Channels == 0 || !w.Described() {
		return false, nil
	}

	// Right after a move, the walker has no such frame.
	if w.size > 0 && w.Source.Joins(w.current, w.Source.Place().Offset) {
		return true, nil
	}

	return w.Source.CopiesStart(w.streamInfo)
}

// judge finds out whether the stream was cut, once the index is after its last sample.
//
// When silence for the last frames goes exactly up to the length in STREAMINFO, the stream has all of its length, even
// when it ends inside a frame. Where that length settles nothing, the pages of an Ogg file can still show a cut.
//
// Parameters:
//   - end: how its bytes end. That is [io.EOF], [io.ErrUnexpectedEOF] inside a frame, or an error for a marker.
//
// Returns:
//   - error: how the stream ends.
func (w *Walker) judge(end error) error {
	// The length says nothing of a stream whose numbers start again.
	counts := !w.Position.Followed
	complete := counts && w.Position.Confirmed(w.Position.Next)

	switch {
	case counts && w.Position.Next < w.streamInfo.Samples:
		return io.ErrUnexpectedEOF
	case complete && w.Block.Silence > 0:
		// Damage in the last frame can lead the decoding past the end.
		return io.EOF
	case !complete && errors.Is(end, io.EOF) && w.Source.Cut():
		return io.ErrUnexpectedEOF
	default:
		return end
	}
}

// silenceRest replaces the block with silence for the damaged frames that no whole frame of the stream
// follows.
func (w *Walker) silenceRest() {
	w.Block.Drop()

	w.Block.Silence = w.Position.Finish()
}
