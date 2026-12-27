// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

// Part is a part of the file in which the indexes only go up, as far as is known.
type Part struct {
	// Low is the start of the first frame, or of the audio.
	Low Place
	// High is an offset after the last frame, and an index that none of the frames reaches.
	High Place
	// Before is the last frame before the part, or the start of the audio. The silence for the samples that the
	// stream lacks before the part shows only from there.
	Before Place
}

// Holds reports whether a frame starts in the part.
//
// Parameters:
//   - at: where the frame starts.
//
// Returns:
//   - bool: whether it does.
func (p *Part) Holds(at Place) bool {
	return p.Low.Offset <= at.Offset && at.Offset < p.High.Offset
}
