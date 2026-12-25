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

// likeness is what a comparison of two stretches shows.
type likeness int

// What a comparison shows.
const (
	// likenessNone means that the two have no frames with the same numbers.
	likenessNone likeness = iota
	// likenessSame means that those frames are the same.
	likenessSame
	// likenessOther means that one of them differs.
	likenessOther
)

// Sizes of what is compared to tell another stream from a repeat.
const (
	// startSize is the size in bytes of a marker and the STREAMINFO after it.
	startSize = 42
	// maxCompared is the most frames that are compared where the numbers go back. Many streams start with silence, and
	// eight frames of the usual size cover 0.7 seconds of it.
	maxCompared = 8
)

// divides reports whether another stream can start with a frame.
//
// None does before the end that Open has found, nor inside the pages of one Ogg stream.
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
// Another stream starts with a page of its own.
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

// compare compares the first frames of the stretch that starts later with those that have the same numbers in the other
// one. The numbers of both have to count the same.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - one: a stretch.
//   - other: another one.
//
// Returns:
//   - likeness: what the first eight of them show.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) compare(ctx context.Context, one, other *stretch) (likeness, error) {
	early, late := one, other
	if one.first.sample > other.first.sample {
		early, late = other, one
	}

	err := d.record(ctx, late)
	if err != nil {
		return likenessNone, err
	}

	err = d.enter(ctx, early, late.first.sample)

	shown := likenessNone

	for at := 0; at < len(late.imprints) && err == nil; at++ {
		var found bool

		wanted := late.imprints[at]

		found, err = d.reach(ctx, wanted.header.FirstSample(late.step))

		switch {
		case !found:
		case wanted != imprint{header: d.position.last, crc: d.crc}:
			return likenessOther, err
		default:
			shown = likenessSame
		}
	}

	return shown, err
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
	d.limit = place{offset: row.last.offset + 1, sample: row.next}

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
//   - first: the first frame of the stream.
//   - low: the last frame before that place.
//   - next: the frame after it.
//
// Returns:
//   - bool: whether a whole frame before that place has the same index. It is also true when the stream needs none
//     there to reach the length in STREAMINFO.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) holds(ctx context.Context, first, low, next mark) (bool, error) {
	if !needs(d.total, d.audio.sample, first.sample, next.sample) {
		return true, nil
	}

	defer d.leave(d.limit, d.position)

	var row stretch

	row.first, row.step = first, d.position.step
	row.add(low.header, low.offset)

	err := d.enter(ctx, &row, next.sample)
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

// record sets the imprints of a stretch that has none yet.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - row: the stretch.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) record(ctx context.Context, row *stretch) error {
	if len(row.imprints) > 0 {
		return nil
	}

	err := d.enter(ctx, row, row.first.sample)
	if err != nil {
		return err
	}

	for range maxCompared {
		// No whole frame comes after the limit, and what does come can be long.
		err = d.nextFrame(ctx, d.limit.offset)
		if err != nil || d.end != nil {
			return err
		}

		row.imprints = append(row.imprints, imprint{header: d.position.last, crc: d.crc})
	}

	return nil
}

// renews reports whether another stream can start with a frame because its number is 0 again.
//
// A stream seldom repeats its first frame.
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

// copied reports whether the marker that the unused bytes start with has the STREAMINFO of the stream itself after it.
// Such a copy starts no other stream. It can follow a part of the stream, as where a download has started again.
//
// Returns:
//   - bool: whether it has. It is false when the stream ends inside the block.
//   - error: a read error.
func (d *Decoder) copied() (bool, error) {
	// While the search looks for the start of the stream, it has none to copy.
	if d.streamInfo.Channels == 0 {
		return false, nil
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
