// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Limits of what opening a stream reads.
const (
	// headSize is the size in bytes of the marker and the STREAMINFO block after it.
	headSize = 42
	// maxSettling is the most frames after the first one that are decoded to find out what the coded
	// numbers count. With no frame missing, two always show it.
	maxSettling = 2
)

// measure finds the length of the file, then goes back to the first sample.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//   - size: the size of the file in bytes.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) measure(ctx context.Context, size int64) error {
	d.limit = place{offset: size, sample: unknown}

	// The next frames show what the coded numbers count, before any search relies on them.
	for met := 0; met < maxSettling && !d.position.settled; met++ {
		err := d.nextFrame(ctx, unknown)
		if err != nil {
			return err
		}
	}

	err := d.locate(ctx, unknown)
	if err != nil {
		return err
	}

	// A search has no use for what comes after the last frame.
	d.limit = place{offset: d.current + d.size, sample: d.position.next}

	return d.rewind(ctx)
}

// readBlocks reads the metadata blocks that the decoder uses, from the unused bytes onward.
//
// A stream cannot go back. When other bytes come before its marker, only STREAMINFO is read, since more
// of them can follow it, as in the pages of an Ogg file.
//
// Returns:
//   - metadata.Blocks: STREAMINFO, and the seek table of a file.
//   - error: a read or seek error, or why the metadata cannot be followed to its end.
func (d *Decoder) readBlocks() (metadata.Blocks, error) {
	var reader io.Reader = &d.source

	types := []metadata.Type{metadata.TypeStreamInfo}
	enclosed := false

	if d.source.file != nil {
		types = append(types, metadata.TypeSeekTable)
	} else if d.source.markers {
		reader, enclosed = io.LimitReader(reader, headSize), true
	}

	blocks, err := metadata.Read(reader, types...)
	if err == nil || enclosed && !errors.Is(err, errRead) {
		return blocks, nil
	}

	return blocks, fmt.Errorf("open stream: %w", err)
}

// readMetadata reads the metadata that starts at the unused bytes, and notes where the audio starts.
//
// In a file, the audio starts where the metadata does when no frame comes right after the metadata. A
// wrong size can lead to bytes in the audio that read as the last block, so only a frame there shows
// that no size was wrong.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: a read or seek error, or why the metadata cannot be followed to its end. Frames can still
//     come after damaged metadata.
func (d *Decoder) readMetadata(ctx context.Context) error {
	start := d.source.offset

	blocks, damage := d.readBlocks()
	if errors.Is(damage, errRead) {
		return damage
	}

	d.source.unread(blocks.Excess)

	d.source.markers = errors.Is(damage, metadata.ErrNoMarker)
	d.streamInfo, d.seekTable = blocks.StreamInfo, blocks.SeekTable
	d.audio.offset = d.source.offset

	if d.source.file == nil {
		return damage
	}

	_, err := d.source.findHeader(ctx, d.audio.offset+1)
	if errors.Is(err, errRead) {
		return err
	}

	if damage != nil || err != nil {
		d.audio.offset = start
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
	d.audio.sample = unknown

	if d.streamInfo.Channels > 0 {
		d.audio.sample = 0
	}

	d.moveTo(d.audio)

	err := d.advance(ctx)
	if err != nil || d.block.left() == 0 {
		return err
	}

	if d.Position() > 0 {
		d.block.silence, d.stats.Silenced = 0, 0
	}

	d.audio.sample, d.first = d.Position(), d.current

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

	for more := true; more; more = errors.Is(err, errMarker) {
		damage = d.readMetadata(ctx)
		if errors.Is(damage, errRead) {
			return damage
		}

		err = d.rewind(ctx)
	}

	d.source.markers = false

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
