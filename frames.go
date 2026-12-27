// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"cmp"
	"context"
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// crcWidth is the number of bits in the CRC-16 that ends a frame.
const crcWidth = 16

// Limits of the work on frames that fail. The unit is one byte read or one sample of one channel.
// Real damage stays far below them. Without them, a crafted stream could make the decoder read the
// same bytes over and over.
const (
	// maxWaste is the work that costs nothing. It is enough for 2,000 stereo frames of 4,096 samples
	// in a row.
	maxWaste = 1 << 24
	// wastePerByte is the work that each byte passed over makes up for.
	wastePerByte = 8
)

// errDamaged means that the bytes after a header are not a whole frame.
var errDamaged = errors.New("damaged frame")

// accept takes the frame in the block as the next one of the stream, and moves past it.
//
// A frame whose audio differs in kind from that of the frames before it ends the stream. When the index
// goes back, the frame can start another stream. The decoder then stays before the frame and gives only
// silence, for the damaged frames before it. It takes the frame when it decodes it again.
//
// Parameters:
//   - header: the frame's header.
func (d *Decoder) accept(header frame.Header) {
	info := infoOf(header)

	d.source.afterMarker = false

	if d.info.Channels == 0 {
		d.info = info
	}

	if info == d.info && d.position.step.restarts(d.position.last, header) {
		d.silenceRest()

		// The index of the frame does not show that it comes after the limit, since it starts again in another stream.
		if d.position.misses(header) || d.past().offset >= d.position.limit.offset {
			d.position.restart(header)
		} else {
			d.position.goBack()
		}

		return
	}

	// Bytes used since the frame before this one, or since a move, were not a whole frame.
	lost, coded := d.source.stream-d.past().stream, d.coded

	d.resynced = lost > 0
	d.current, d.stream = d.source.offset, d.source.stream

	d.source.pass(d.reader.Offset())

	d.size, d.coded = d.source.end-d.current, int64(d.reader.Offset())

	if info != d.info {
		d.end = io.EOF
		d.silenceRest()

		return
	}

	if d.position.step == 0 {
		d.position.guess(header, d.streamInfo)
	}

	// The missing frames can be as small as either of the two around them.
	d.block.silence = d.position.pass(header, lost, min(coded, d.coded))
}

// advance moves to the next samples that Read gives and leaves out those before an index. No samples are
// left when the stream has ended, or when the index is the end of the stream that the file starts with.
//
// Parameters:
//   - ctx: cancels the search for the next frame.
//   - from: the index, or -1 to leave out nothing.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) advance(ctx context.Context, from int64) error {
	resynced := false

	for d.block.left() == 0 || !d.passed(from) {
		err := d.nextFrame(ctx, unknown)
		if err != nil || d.end != nil && d.block.left() == 0 {
			return err
		}

		resynced = d.resynced
	}

	d.block.skip(max(from-d.Position(), 0))

	d.stats.Silenced += d.block.silence

	if d.block.left() > d.block.silence {
		d.stats.Frames++
	}

	// The bytes passed over come before the frame, or before the silence for them. An index after both leaves
	// them out.
	if resynced && d.Position()+d.block.silence > from {
		d.stats.Resyncs++
	}

	return nil
}

// atLimit reports whether the decoder has moved past the stream that the file starts with.
//
// The index alone does not show it, since the stream can repeat its last frames.
//
// Returns:
//   - bool: whether it has.
func (d *Decoder) atLimit() bool {
	return d.position.next >= d.position.limit.sample && d.current+d.size >= d.position.limit.offset
}

// charge counts the work on a frame that failed. When such frames have cost more than whole ones make up for, the
// search for the next frame leaves out some bytes in return.
//
// Parameters:
//   - header: the frame's header.
func (d *Decoder) charge(header frame.Header) {
	// The reader goes on past the last byte when the stream ends inside the frame.
	read := min(d.reader.Offset(), d.source.buffer.Len())

	// The search goes on one byte later, so it reads these bytes again.
	d.source.work.done += int64(read)

	d.waste += int64(header.BlockSize*header.Channels + read)

	skipped := min((d.waste-maxWaste)/wastePerByte, int64(d.source.buffer.Len()-1))
	if skipped > 0 {
		d.source.pass(int(skipped))

		d.waste -= skipped * wastePerByte
	}
}

// decodeFrame decodes the frame that the unused bytes start with into the block.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - error: [io.ErrUnexpectedEOF] when the stream ends inside the frame, an error for damage, or a
//     read error, after which the frame can be decoded again.
func (d *Decoder) decodeFrame(header frame.Header) error {
	// A few bytes can hold many samples.
	d.source.work.done += int64(header.BlockSize*header.Channels) / wastePerByte

	err := d.readFrame(header)
	if err == nil {
		size := int64(d.reader.Offset())

		d.largest = max(d.largest, size)

		// Work that gave samples makes up for work that gave none.
		d.waste = max(d.waste-size*wastePerByte-int64(header.BlockSize*header.Channels), 0)

		return nil
	}

	d.block.drop()

	if errors.Is(err, errRead) {
		return err
	}

	d.charge(header)

	// A frame of another format is none of the stream's. Nor is one after the end that STREAMINFO confirms.
	if infoOf(header) == d.info && !d.position.confirmed(d.position.next) {
		d.position.miss(header)
	}

	// Damage can also lead the decoding of a whole frame past the end of the stream.
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return errDamaged
}

// finish ends the stream, after silence for the damaged frames that no whole frame follows. At a marker, it gives only
// that silence when STREAMINFO has a length.
//
// Parameters:
//   - end: [io.EOF], [io.ErrUnexpectedEOF] when the stream ends inside a frame, or an error for the marker of another
//     stream.
func (d *Decoder) finish(end error) {
	d.silenceRest()

	// Foreign frames can bring a marker. It shows the end of the stream only when that is not at the length in
	// STREAMINFO.
	if errors.Is(end, errMarker) && d.position.total > 0 {
		d.source.afterMarker = true

		return
	}

	// Only the length in STREAMINFO shows that a stream was cut between two frames. It says nothing of
	// a stream whose numbers start again.
	if !d.position.followed && d.position.next < d.streamInfo.Samples {
		end = io.ErrUnexpectedEOF
	}

	d.end = end
}

// nextFrame decodes the next whole frame into the block, with silence for the samples that the stream
// lacks before it.
//
// Bytes that are not a whole frame are passed over. When no whole frame is left, the stream ends and
// the block holds only the silence for damaged frames. It also ends at a marker where a search stops at one, unless
// STREAMINFO has a length. The block then holds only that silence too, and the next call goes on after the marker.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - until: the offset in the stream before which the frame has to start.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (d *Decoder) nextFrame(ctx context.Context, until int64) error {
	d.block.drop()

	d.resynced = false

	end := io.EOF

	for d.end == nil {
		header, err := d.nextHeader(ctx, until)
		if err == nil {
			err = d.decodeFrame(header)
		}

		switch {
		case err == nil:
			d.accept(header)

			return nil
		case errors.Is(err, errRead):
			// A stream can fail with the errors that mark its end below.
			return err
		case errors.Is(err, io.EOF):
			d.finish(end)

			return nil
		case errors.Is(err, errMarker):
			d.finish(errMarker)

			return nil
		case errors.Is(err, io.ErrUnexpectedEOF):
			end = io.ErrUnexpectedEOF
		case !errors.Is(err, errDamaged):
			return err
		default:
		}

		d.source.pass(1)
	}

	return nil
}

// nextHeader moves to the next frame header. It passes over a marker that starts no other stream, and over every other
// one from there to the next whole frame.
//
// Parameters:
//   - ctx: cancels the search.
//   - until: the offset in the stream before which the header has to start.
//
// Returns:
//   - frame.Header: the header, with what it leaves to STREAMINFO.
//   - error: [io.EOF] when no header is left, [io.ErrUnexpectedEOF] when the stream ends inside one, an error for the
//     marker of another stream, a read or seek error, or the context's error.
func (d *Decoder) nextHeader(ctx context.Context, until int64) (frame.Header, error) {
	header, err := d.source.findHeader(ctx, until)

	if errors.Is(err, errMarker) {
		harmless, failure := d.harmless()
		if failure != nil {
			return header, failure
		}

		if !harmless {
			return header, err
		}

		d.source.afterMarker = true

		d.source.pass(1)

		header, err = d.source.findHeader(ctx, until)
	}

	if err != nil {
		return header, err
	}

	header.SampleRate = cmp.Or(header.SampleRate, d.streamInfo.SampleRate)
	header.BitDepth = cmp.Or(header.BitDepth, d.streamInfo.BitDepth)

	return header, nil
}

// passed reports whether the decoder has moved past a sample, or past the stream that the file starts with.
//
// Foreign frames can have a higher index than the end of the stream. The index alone does not show that end.
//
// Parameters:
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether it has.
func (d *Decoder) passed(sample int64) bool {
	return d.atLimit() || d.position.next > sample && sample != d.position.limit.sample
}

// readFrame decodes a frame into the block and checks it.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - error: why the bytes are not a whole frame, [io.EOF] when the stream ends inside it, or a read
//     error.
func (d *Decoder) readFrame(header frame.Header) error {
	// This comes first, since the work on a frame that fails is counted up to where the reader stands.
	d.reader.Reset(d.source.buffer.Bytes(), header.Size, &d.source)

	// Neither the header nor STREAMINFO gives the bit depth.
	if header.BitDepth == 0 {
		return errDamaged
	}

	err := d.block.decode(&d.reader, header)
	if err != nil {
		return err
	}

	d.reader.Align()

	d.crc = d.reader.Unsigned(crcWidth)

	err = d.reader.Err()
	if err != nil {
		return err //nolint:wrapcheck // The caller tells the errors apart and drops them.
	}

	if !frame.CheckCRC(d.source.buffer.Bytes()[:d.reader.Offset()]) {
		return errDamaged
	}

	return nil
}

// silenceRest replaces the block with silence for the damaged frames that no whole frame of the stream
// follows.
func (d *Decoder) silenceRest() {
	d.block.drop()

	d.block.silence = d.position.finish()
}

// infoOf returns the format of a frame.
//
// Parameters:
//   - header: the frame's header, with what STREAMINFO fills in.
//
// Returns:
//   - Info: the format.
func infoOf(header frame.Header) Info {
	return Info{SampleRate: header.SampleRate, Channels: header.Channels, BitDepth: header.BitDepth}
}
