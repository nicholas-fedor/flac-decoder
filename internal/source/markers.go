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
	for s.buffer.Len() < startSize {
		_, err := s.More()
		if errors.Is(err, ErrRead) {
			return false, err
		}

		// Frames can still come in the few bytes that are left.
		if err != nil {
			return false, nil //nolint:nilerr // The end of the stream shows that no copy comes there.
		}
	}

	start := bytes.NewReader(s.buffer.Bytes()[:startSize])

	blocks, _ := metadata.Read(start, metadata.TypeStreamInfo) //nolint:errcheck // Only STREAMINFO counts.

	return blocks.StreamInfo == info, nil
}

// FoundFrame notes that a frame starts at the unused bytes. The metadata after a marker has ended before that, so the
// next marker stops a search again.
func (s *Source) FoundFrame() {
	s.afterMarker = false
}

// FoundMarker ends the search for the marker that starts the stream. [metadata.Read] calls it when it has read the
// marker.
func (s *Source) FoundMarker() {
	s.markers = NoLimit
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
