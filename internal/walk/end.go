// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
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
// When that silence goes exactly up to that length, the stream has all of its length, even when it ends inside a frame.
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

	// Only the length in STREAMINFO shows whether samples are missing at the end. It says nothing of a stream whose
	// numbers start again.
	switch {
	case w.Position.Followed:
	case w.Position.Next < w.streamInfo.Samples:
		end = io.ErrUnexpectedEOF
	case w.Block.Silence > 0 && w.Position.Confirmed(w.Position.Next):
		// Damage in the last frame can lead the decoding past the end.
		end = io.EOF
	default:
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
