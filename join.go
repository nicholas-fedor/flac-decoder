// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// imprint tells a frame from any other. A frame that a stream repeats has the same one again.
type imprint struct {
	// header is the frame's header.
	header frame.Header
	// crc is the CRC-16 of the frame.
	crc int
}

// Sizes of what is compared to tell another stream from a repeat.
const (
	// startSize is the size in bytes of a marker and the STREAMINFO after it.
	startSize = 42
	// maxCompared is the most frames that are compared where the numbers go back. Many streams start with silence, and
	// eight frames of the usual size cover 0.7 seconds of it.
	maxCompared = 8
)

// starts reports whether the frame decoded last starts another stream. A stream can also repeat some of
// its frames, and its numbers then go back too.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - low: the frame before it.
//   - end: where that frame ends, and the index of the first sample after it.
//
// Returns:
//   - bool: whether it does. The decoder stands after the frame when it does not.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) starts(ctx context.Context, low mark, end place) (bool, error) {
	// Another stream in an Ogg file starts with a page of its own.
	if d.source.pages != nil && d.source.pages.Joins(end.offset-1, d.current) {
		return false, nil
	}

	if d.streamInfo.Samples == end.sample {
		return true, nil
	}

	// A stream seldom repeats its first frame. The length in STREAMINFO shows when it does.
	if d.position.last.Number == 0 && low.header.Number > 0 && d.streamInfo.Samples != d.limit.sample {
		return true, nil
	}

	return d.differs(ctx, end)
}

// differs reports whether the frame decoded last or one of the next few is another one than the stream has in its
// place. They are then no repeat.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - end: where the frames before the one decoded last end, and the index of the first sample after them.
//
// Returns:
//   - bool: whether one differs. The decoder stands after the frame decoded last again when none does.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) differs(ctx context.Context, end place) (bool, error) {
	here, limit := d.here(), d.limit

	others, err := d.imprints(ctx)
	if err != nil {
		return false, err
	}

	d.limit = end

	err = d.approach(ctx, here.sample)

	differs := false
	for at := 0; at < len(others) && err == nil && !differs; at++ {
		differs, err = d.replaces(ctx, others[at])
	}

	d.limit = limit

	if differs || err != nil {
		return differs, err
	}

	d.moveTo(here)

	return false, d.nextFrame(ctx, unknown)
}

// imprints returns what tells the frame decoded last and the next ones from other frames, up to where the numbers go
// back again.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//
// Returns:
//   - []imprint: the imprints of at most eight frames.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) imprints(ctx context.Context) ([]imprint, error) {
	var found []imprint

	for len(found) < maxCompared && d.position.last.BlockSize > 0 {
		found = append(found, imprint{header: d.position.last, crc: d.crc})

		// No whole frame comes after the limit, and what does come can be long.
		err := d.nextFrame(ctx, d.limit.offset)
		if err != nil {
			return nil, err
		}
	}

	return found, nil
}

// replaces moves on to the first sample of a frame, and reports whether the stream has another frame there.
//
// Parameters:
//   - ctx: cancels the search for the sample.
//   - other: the frame, whose index is above that of the frame that the last call looked for.
//
// Returns:
//   - bool: whether it has. It is false when the stream lacks the sample.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) replaces(ctx context.Context, other imprint) (bool, error) {
	sample := other.header.FirstSample(d.position.step)

	// Decoding each frame on the way would let a crafted file make the check decode thousands of them many times.
	for d.end == nil && d.position.bound(d.position.last) <= sample {
		header, err := d.nextHeader(ctx, d.limit.offset)
		if errors.Is(err, errRead) {
			return false, err
		}

		if err == nil && d.position.bound(header) <= sample {
			d.source.pass(1)

			continue
		}

		err = d.nextFrame(ctx, d.limit.offset)
		if err != nil {
			return false, err
		}

		break
	}

	covers := d.here().sample <= sample && sample < d.position.bound(d.position.last)

	return covers && other != imprint{header: d.position.last, crc: d.crc}, nil
}

// copied reports whether the marker that the unused bytes start with has the STREAMINFO of the stream itself after it.
// Such a copy starts no other stream. It can follow a part of the stream, as where a download has started again.
//
// Returns:
//   - bool: whether it has.
//   - error: a read error, or [io.EOF] when the file ends inside the block.
func (d *Decoder) copied() (bool, error) {
	// While the search looks for the start of the stream, it has none to copy.
	if d.streamInfo.Channels == 0 {
		return false, nil
	}

	for d.source.buffer.Len() < startSize {
		_, err := d.source.More()
		if err != nil {
			return false, err
		}
	}

	start := bytes.NewReader(d.source.buffer.Bytes()[:startSize])

	blocks, _ := metadata.Read(start, metadata.TypeStreamInfo) //nolint:errcheck // Only STREAMINFO counts.

	return blocks.StreamInfo == d.streamInfo, nil
}
