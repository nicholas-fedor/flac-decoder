// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// startSize is the size in bytes of a marker and the STREAMINFO after it.
const startSize = 42

// begins reports whether another stream starts with a frame that has the number 0 again.
//
// One of the first eight frames has to differ from that of the first stream. Otherwise that stream can have started
// again, as where a download broke off. Only frames that start within 32 KiB count, since those further on can be those
// of a third stream.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - stream: the first stretch of the first stream.
//   - next: the frame.
//
// Returns:
//   - bool: whether one does for certain.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) begins(ctx context.Context, stream *stretch, next mark) (bool, error) {
	defer d.leave(d.position)

	// Nothing shows yet how far its numbers go on.
	rest := stream.scope()

	rest.start, rest.limit = next.place, d.position.limit
	rest.limit.offset = min(next.offset+walkSize, rest.limit.offset)

	imprints, err := d.recordFirst(ctx, stream)
	if err != nil {
		return false, err
	}

	shown, err := d.resemble(ctx, rest, imprints)

	return shown == likenessOther, err
}

// divides reports whether another stream can start with a frame.
//
// None does before the end that Open has found, nor where the pages of an Ogg file show that the stream goes on.
//
// Parameters:
//   - low: the frame before it.
//   - next: the frame.
//
// Returns:
//   - bool: whether one can.
func (d *Decoder) divides(low, next mark) bool {
	return !d.position.final() && !d.joined(low.offset, next.offset)
}

// joined reports whether the pages of an Ogg file show that a frame belongs to the same stream as one before it.
//
// Another stream starts with a first page. When one with the same number comes between the frames, the pages do not
// tell. The stream can have started again there, or another one can have that number. A frame after the last page of
// the stream does not belong to it.
//
// The decoder has to have read on from the first frame to the second. Pages that it has jumped over do not count.
//
// Parameters:
//   - before: where that one starts.
//   - next: where the frame starts.
//
// Returns:
//   - bool: whether they do. It is false in a native file.
func (d *Decoder) joined(before, next int64) bool {
	return d.source.pages != nil && d.source.pages.Joins(before, next)
}

// enter moves to a sample in a stretch. Every search keeps to the stretch until the decoder leaves it.
//
// Parameters:
//   - ctx: cancels the search.
//   - within: the scope of the stretch. What is known of the length of the stream stays as it is.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) enter(ctx context.Context, within scope, sample int64) error {
	within.total, within.surveyed = d.position.total, d.position.surveyed
	d.position.scope = within

	d.moveTo(within.start)

	// The numbers of a stretch only go up.
	_, err := d.approach(ctx, sample, d.position.whole())

	return err
}

// holds reports whether the stream has already had a frame that comes where the numbers go down.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - stream: the frames before that place.
//   - next: the frame after it.
//
// Returns:
//   - bool: whether a whole frame before that place has the same index. It is also true when the stream needs none
//     there to reach the length in STREAMINFO.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) holds(ctx context.Context, stream *stretch, next mark) (bool, error) {
	if !d.position.needs(stream.first.place, next.sample) {
		return true, nil
	}

	defer d.leave(d.position)

	err := d.enter(ctx, stream.scope(), next.sample)
	if err != nil {
		return false, err
	}

	return d.reach(ctx, next.sample)
}

// leave goes back to the start of the scope that the decoder had before it entered a stretch.
//
// Parameters:
//   - before: the position at that time.
func (d *Decoder) leave(before position) {
	d.position = before

	d.moveTo(d.position.start)
}

// reach moves on to a sample.
//
// Parameters:
//   - ctx: cancels the search for the sample.
//   - sample: its index, which is above that of the last call.
//
// Returns:
//   - bool: whether a whole frame has it. The decoder then stands after that frame.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) reach(ctx context.Context, sample int64) (bool, error) {
	// Decoding each frame on the way would let a crafted file make the check decode thousands of them many times.
	for d.end == nil && d.position.step.bound(d.position.last) <= sample {
		header, err := d.nextHeader(ctx, d.position.limit.offset)
		if errors.Is(err, errRead) {
			return false, err
		}

		if err == nil && d.position.step.bound(header) <= sample {
			d.source.pass(1)

			continue
		}

		err = d.nextFrame(ctx, d.position.limit.offset)
		if err != nil {
			return false, err
		}

		break
	}

	return d.here().sample <= sample && sample < d.position.step.bound(d.position.last), nil
}

// renews reports whether another stream can start with a frame because its number is 0 again. The first stream can also
// start again there. While STREAMINFO has a length, that length decides instead.
//
// Parameters:
//   - low: the frame before it.
//   - next: the frame.
//
// Returns:
//   - bool: whether one can.
func (d *Decoder) renews(low, next mark) bool {
	return d.position.total == 0 && next.header.Number == 0 && low.header.Number > 0 && d.divides(low, next)
}

// starts reports whether the frame decoded last starts another stream.
//
// Parameters:
//   - ctx: cancels the search for the frames to compare.
//   - first: the first frame of the first stream.
//   - low: the frame before the one decoded last.
//   - end: the index of the first sample after that one.
//
// Returns:
//   - bool: whether it does for certain.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) starts(ctx context.Context, first, low mark, end int64) (bool, error) {
	next := mark{place: d.here(), header: d.position.last}

	var stream stretch

	stream.first, stream.step = first, d.position.step
	stream.add(low)

	switch {
	case d.position.confirmed(end) && d.divides(low, next):
		// Frames that end at that length are foreign when the stream goes on with one that it still lacks.
		return d.holds(ctx, &stream, next)
	case d.renews(low, next):
		return d.begins(ctx, &stream, next)
	default:
		return false, nil
	}
}

// harmless reports whether the marker that the unused bytes start with starts no other stream.
//
// None starts where the pages of an Ogg file show that the stream goes on after the last frame. A marker with the
// STREAMINFO of the stream itself after it is a copy. It can follow a part of the stream, as where a download has
// started again.
//
// Returns:
//   - bool: whether it starts none. It is false when the stream ends inside the block.
//   - error: a read error.
func (d *Decoder) harmless() (bool, error) {
	// While the search looks for the start of the stream, it has none that goes on or that a marker can copy.
	if d.streamInfo.Channels == 0 {
		return false, nil
	}

	// Right after a move, the decoder has no such frame.
	if d.size > 0 && d.joined(d.current, d.source.offset) {
		return true, nil
	}

	for d.source.buffer.Len() < startSize {
		_, err := d.source.More()
		if errors.Is(err, errRead) {
			return false, err
		}

		// Frames can still come in the few bytes that are left.
		if err != nil {
			return false, nil //nolint:nilerr // The end of the stream shows that no copy comes there.
		}
	}

	start := bytes.NewReader(d.source.buffer.Bytes()[:startSize])

	blocks, _ := metadata.Read(start, metadata.TypeStreamInfo) //nolint:errcheck // Only STREAMINFO counts.

	return blocks.StreamInfo == d.streamInfo, nil
}
