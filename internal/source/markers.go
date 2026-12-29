// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// startSize is the size in bytes of a marker and the STREAMINFO after it.
const startSize = 42

// AfterMarker reports whether the source has gone past a marker since the last frame or move.
//
// Returns:
//   - bool: whether it has.
func (s *Source) AfterMarker() bool {
	return s.afterMarker
}

// CopiesStart reports whether the marker that the unused bytes start with has a certain STREAMINFO after it. It uses no
// bytes.
//
// Parameters:
//   - info: the STREAMINFO.
//
// Returns:
//   - bool: whether it has. It is false when the stream ends inside the block.
//   - error: [ErrRead].
func (s *Source) CopiesStart(info metadata.StreamInfo) (bool, error) {
	found, err := s.startInfo()

	return found == info, err
}

// Declared returns the STREAMINFO that a search has gone past since the last used frame. It belongs to another stream.
//
// Returns:
//   - metadata.StreamInfo: what it says, or the zero StreamInfo when there was none.
func (s *Source) Declared() metadata.StreamInfo {
	return s.declared
}

// FoundFrame notes that a frame starts at the unused bytes. The metadata after a marker has ended before that, so the
// next marker stops a search again.
func (s *Source) FoundFrame() {
	s.afterMarker, s.framed = false, true
}

// FoundMarker ends the search for the marker that starts the stream. [metadata.Read] calls it when it has read the
// marker.
func (s *Source) FoundMarker() {
	s.markers = NoLimit
}

// PassFrame uses a whole frame, which the unused bytes start with. A STREAMINFO before it says nothing of later ones.
//
// Parameters:
//   - count: the size of the frame in bytes.
func (s *Source) PassFrame(count int) {
	var none metadata.StreamInfo

	s.Pass(count)

	s.declared = none
}

// PassMarker makes searches go on past the marker that the last one has stopped at, and past every other one up to the
// next frame or move. The metadata after a marker can hold the marker of other data.
func (s *Source) PassMarker() {
	s.afterMarker = true
}

// StopAtMarkers makes searches for a frame header also stop at a marker that starts a stream, until [Source.Release].
//
// Parameters:
//   - from: an offset in the file. Only a search that starts there or after it stops at a marker.
func (s *Source) StopAtMarkers(from int64) {
	s.markers = from
}

// noteStart notes the STREAMINFO of another stream, whose marker the unused bytes start with. It uses none of them.
//
// Returns:
//   - error: [ErrRead].
func (s *Source) noteStart() error {
	info, err := s.startInfo()
	if err != nil {
		return err
	}

	s.framed, s.declared = false, info

	return nil
}

// startInfo returns the STREAMINFO after the marker that the unused bytes start with. It uses none of them.
//
// Returns:
//   - metadata.StreamInfo: what it says. It is the zero StreamInfo when it is damaged or the stream ends inside it.
//   - error: [ErrRead].
func (s *Source) startInfo() (metadata.StreamInfo, error) {
	var none metadata.StreamInfo

	for s.buffer.Len() < startSize {
		_, err := s.More()
		if errors.Is(err, ErrRead) {
			return none, err
		}

		// Frames can still come in the few bytes that are left.
		if err != nil {
			return none, nil //nolint:nilerr // The end of the stream shows that no STREAMINFO comes there.
		}
	}

	start := bytes.NewReader(s.buffer.Bytes()[:startSize])

	blocks, _ := metadata.Read(start, metadata.TypeStreamInfo) //nolint:errcheck // Only STREAMINFO counts.

	return blocks.StreamInfo, nil
}
