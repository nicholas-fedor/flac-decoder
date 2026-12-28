// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"errors"
	"fmt"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// readMetadata reads the metadata that starts at the unused bytes, and notes where to look for the first frame.
//
// A wrong size leads the metadata into the audio, where chance bytes can read as the last block. Only a frame right
// after that block shows that no size was wrong. Otherwise the search starts where the metadata does.
//
// Returns:
//   - error: a read or seek error, or why the metadata cannot be followed to its end. Frames can still
//     come after damaged metadata.
func (w *Walker) readMetadata() error {
	start := w.Source.Place()

	blocks, damage := metadata.Read(w.Source, metadata.TypeStreamInfo, metadata.TypeSeekTable)
	if damage != nil {
		damage = fmt.Errorf("open stream: %w", damage)
	}

	if errors.Is(damage, source.ErrRead) {
		return damage
	}

	w.streamInfo, w.seekTable = blocks.StreamInfo, nil
	w.Position.Total, w.Position.Largest = w.streamInfo.Samples, w.streamInfo.MaxBlockSize
	w.Position.LargestFrame, w.Position.Splice = int64(w.streamInfo.MaxFrameSize), splice(blocks.SeekTable)

	// The offsets in a seek table are those of a native stream. Only the first frame has the same one in an Ogg stream.
	if w.Source.Seekable() && !w.Source.Paged() {
		w.seekTable = blocks.SeekTable
	}

	start, err := w.Source.EndMetadata(start, damage)
	if err != nil {
		return err
	}

	w.Position.Start = start

	return damage
}

// splice returns the index of the sample that a seek table names for the first frame.
//
// Parameters:
//   - points: the seek table, or nil.
//
// Returns:
//   - int64: the index, or 0 when the table names none.
func splice(points []metadata.SeekPoint) int64 {
	for _, point := range points {
		if point.Offset == 0 {
			return point.Sample
		}
	}

	return 0
}
