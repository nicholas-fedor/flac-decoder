// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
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
func (d *Decoder) readMetadata() error {
	start := d.source.offset
	types := []metadata.Type{metadata.TypeStreamInfo}

	if d.source.input.file != nil {
		types = append(types, metadata.TypeSeekTable)
	}

	blocks, damage := metadata.Read(&d.source, types...)
	if damage != nil {
		damage = fmt.Errorf("open stream: %w", damage)
	}

	if errors.Is(damage, errRead) {
		return damage
	}

	d.streamInfo, d.seekTable = blocks.StreamInfo, blocks.SeekTable
	d.position.Total = d.streamInfo.Samples

	// The offsets in a seek table are those of a native stream.
	if d.source.pages != nil {
		d.seekTable = nil
	}

	follows, err := d.source.startsFrame()
	if err != nil {
		return err
	}

	d.position.Start.Offset = start
	follows = follows && damage == nil

	// Only a stream keeps the bytes for the search. A file reads them again, since the metadata can have left out
	// damaged pages between them.
	if follows || d.source.input.file != nil {
		d.source.pass(d.source.ahead)
	}

	if follows {
		d.position.Start.Offset = d.source.offset
	}

	return damage
}

// rewind goes to the first frame.
//
// A stream with STREAMINFO starts at sample 0, so a first frame with a higher index shows a gap. A
// gap too long to fill with silence shows a stream that was joined midway instead.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) rewind(ctx context.Context) error {
	var none Stats

	d.stats = none
	d.position.Start.Sample = timeline.Unknown

	if d.streamInfo.Channels > 0 {
		d.position.Start.Sample = 0
	}

	d.moveTo(d.position.Start)

	err := d.advance(ctx, -1)

	d.first = d.current

	if err != nil || d.block.left() == 0 {
		return err
	}

	if d.Position() > 0 {
		d.block.silence, d.stats.Silenced = 0, 0
	}

	d.position.Start.Sample = d.Position()

	return nil
}

// start reads the metadata and decodes the first whole frame. A marker before that frame starts the
// metadata again.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: [ErrNoStream], a read error, the context's error, or [io.ErrUnexpectedEOF] when the
//     stream ends inside its metadata and no frame is found.
func (d *Decoder) start(ctx context.Context) error {
	var damage, err error

	d.source.markers = 0

	for more := true; more; more = errors.Is(d.end, errMarker) {
		damage = d.readMetadata()
		if errors.Is(damage, errRead) {
			return damage
		}

		err = d.rewind(ctx)
	}

	d.source.markers = timeline.Unknown

	switch {
	case err != nil || d.block.left() > 0:
		return err
	case errors.Is(damage, io.ErrUnexpectedEOF):
		return damage
	case d.streamInfo.Channels == 0:
		return ErrNoStream
	default:
	}

	d.info = Info{
		SampleRate: d.streamInfo.SampleRate,
		Channels:   d.streamInfo.Channels,
		BitDepth:   d.streamInfo.BitDepth,
	}

	return nil
}
