// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"encoding/binary"
	"math"
)

// SeekPoint gives the place of one frame in the stream.
type SeekPoint struct {
	// Sample is the index of the frame's first sample.
	Sample int64
	// Offset is the offset in bytes of the frame from the first frame of the stream.
	Offset int64
	// BlockSize is the number of samples per channel in the frame.
	BlockSize int
}

// Seek points.
const (
	// seekPointSize is the size of a seek point in bytes.
	seekPointSize = 18
	// seekOffsetAt is the offset in a seek point of the frame's offset.
	seekOffsetAt = 8
	// seekBlockSizeAt is the offset in a seek point of the frame's block size.
	seekBlockSizeAt = 16
)

// ParseSeekTable parses the body of a seek table block.
//
// The points are what the stream claims, in its order. Placeholder points are left out, and so is a
// point whose sample or offset is above the largest int64.
//
// Parameters:
//   - body: the block's body. Bytes after the last whole point are ignored.
//
// Returns:
//   - []SeekPoint: the seek points, which is never nil.
func ParseSeekTable(body []byte) []SeekPoint {
	// The body can hold far more placeholders than points.
	points := []SeekPoint{}

	for ; len(body) >= seekPointSize; body = body[seekPointSize:] {
		sample := binary.BigEndian.Uint64(body)
		offset := binary.BigEndian.Uint64(body[seekOffsetAt:])

		// A placeholder has every bit of its sample set.
		if sample > math.MaxInt64 || offset > math.MaxInt64 {
			continue
		}

		points = append(points, SeekPoint{
			Sample:    int64(sample),
			Offset:    int64(offset),
			BlockSize: int(binary.BigEndian.Uint16(body[seekBlockSizeAt:])),
		})
	}

	return points
}
