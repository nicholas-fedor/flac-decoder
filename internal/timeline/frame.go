// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import "github.com/nicholas-fedor/flac-decoder/frame"

// Frame is a frame at its place in a file.
type Frame struct {
	Place

	// Header is the frame's header.
	Header frame.Header
}

// Counted returns the place of the frame when its number counts something else.
//
// Parameters:
//   - step: what the number counts.
//
// Returns:
//   - Place: where the frame starts, and the index of its first sample.
func (f *Frame) Counted(step Numbering) Place {
	return Place{Offset: f.Offset, Sample: f.Header.FirstSample(int(step)), Stream: f.Stream}
}
