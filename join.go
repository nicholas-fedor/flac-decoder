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
	defer d.leave(d.limit, d.position)

	var rest stretch

	// Nothing shows yet how far its numbers go on.
	rest.first, rest.next, rest.step = next, d.limit.sample, stream.step
	rest.last.offset = min(next.offset+walkSize, d.limit.offset) - 1

	imprints, err := d.recordFirst(ctx, stream)
	if err != nil {
		return false, err
	}

	shown, err := d.resemble(ctx, &rest, imprints)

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
	return d.position.found == 0 && !d.joined(low.offset, next.offset)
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

// enter moves to a sample in a stretch. The limit is that of the stretch until the decoder leaves it.
//
// Parameters:
//   - ctx: cancels the search.
//   - row: the stretch.
//   - sample: the index of the sample.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) enter(ctx context.Context, row *stretch, sample int64) error {
	d.limit = place{offset: row.last.offset + 1, sample: row.next, stream: 0}

	// Every move goes back to what the numbers of the stretch count.
	d.position.found, d.position.proven = row.step, true

	d.moveTo(row.first.place)

	// The numbers of a stretch only go up.
	_, err := d.approach(ctx, sample, part{low: row.first.place, high: d.limit, before: row.first.place})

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
	if !needs(d.total, d.audio.sample, stream.first.sample, next.sample) {
		return true, nil
	}

	defer d.leave(d.limit, d.position)

	err := d.enter(ctx, stream, next.sample)
	if err != nil {
		return false, err
	}

	return d.reach(ctx, next.sample)
}

// leave goes back to the start of the audio, to the limit of the stream and to what the numbers count there.
//
// Parameters:
//   - limit: the end of the stream.
//   - before: the position before the decoder entered a stretch.
func (d *Decoder) leave(limit place, before position) {
	d.limit, d.position = limit, before

	d.moveTo(d.audio)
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

	return d.here().sample <= sample && sample < d.position.bound(d.position.last), nil
}

// renews reports whether another stream can start with a frame because its number is 0 again. The first stream can also
// start again there.
//
// Parameters:
//   - low: the frame before it.
//   - next: the frame.
//
// Returns:
//   - bool: whether one can.
func (d *Decoder) renews(low, next mark) bool {
	return next.header.Number == 0 && low.header.Number > 0 && d.divides(low, next)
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
	case d.confirmed(end) && d.divides(low, next):
		// Frames that end at that length are foreign when the stream goes on with one that it still lacks.
		return d.holds(ctx, &stream, next)
	case d.total == 0 && d.renews(low, next):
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
