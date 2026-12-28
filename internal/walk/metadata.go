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
	start := w.Source.Place().Offset
	types := []metadata.Type{metadata.TypeStreamInfo}

	if w.Source.Seekable() {
		types = append(types, metadata.TypeSeekTable)
	}

	blocks, damage := metadata.Read(w.Source, types...)
	if damage != nil {
		damage = fmt.Errorf("open stream: %w", damage)
	}

	if errors.Is(damage, source.ErrRead) {
		return damage
	}

	w.streamInfo, w.seekTable = blocks.StreamInfo, blocks.SeekTable
	w.Position.Total, w.Position.Largest = w.streamInfo.Samples, w.streamInfo.MaxBlockSize

	// The offsets in a seek table are those of a native stream.
	if w.Source.Paged() {
		w.seekTable = nil
	}

	follows, err := w.Source.EndMetadata(damage)
	if err != nil {
		return err
	}

	w.Position.Start.Offset = start

	if follows {
		w.Position.Start.Offset = w.Source.Place().Offset
	}

	return damage
}
