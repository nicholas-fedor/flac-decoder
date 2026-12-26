// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Decoder decodes a FLAC stream into samples.
//
// It is not safe for concurrent use.
type Decoder struct {
	// end is how the stream ended, or nil while it goes on.
	end error
	// seekTable holds the seek points, or is nil when the stream has none.
	seekTable []metadata.SeekPoint
	// parts are the parts of the file up to the limit. There are none until every header has been read, which only
	// a file whose numbers do not fit together needs.
	parts []part
	// reader reads the bits of a frame.
	reader bits.Reader
	// block holds the samples that Read gives next.
	block block
	// spare is the block that a seek decodes into, so that a seek that fails can go back to the other.
	spare block
	// source holds the bytes from the next frame onward.
	source source
	// position is where the stream goes on after the block.
	position position
	// streamInfo describes the stream, or is the zero StreamInfo when the stream does not.
	streamInfo metadata.StreamInfo
	// info describes the audio, or is the zero Info before the first frame.
	info Info
	// stats counts what decoding has met.
	stats Stats
	// audio is the place where the search for the first frame starts, and the index of the first
	// sample there is.
	audio place
	// limit is the end of the stream that the file starts with, or the zero place for a stream that cannot
	// seek.
	limit place
	// total is the length in STREAMINFO. It is 0 when that is unknown, or when the frames have shown that the stream
	// does not end there.
	total int64
	// first is the offset of the first whole frame, from which seek points count.
	first int64
	// current is the offset of the frame decoded last, or where the decoder moved since.
	current int64
	// size is the number of bytes that the frame at current takes up in the file, or 0 when the decoder has not
	// decoded it.
	size int64
	// stream is the same offset as current in the FLAC stream itself, which leaves out the other bytes of an Ogg file.
	stream int64
	// coded is the number of bytes of that frame in the FLAC stream itself. It is 0 when size is 0.
	coded int64
	// crc is the CRC-16 of the frame decoded last.
	crc int
	// largest is the size in bytes of the largest frame decoded.
	largest int64
	// waste is the work spent on frames that failed, less what the bytes and the frames since have
	// made up for.
	waste int64
	// resynced reports whether bytes that are not a whole frame were passed over to reach the frame decoded last.
	resynced bool
	// surveyed reports whether the headers of all frames have shown the end of the stream, when STREAMINFO has no right
	// length. No other stream starts before that end then.
	surveyed bool
}

// Info describes the audio of a stream.
type Info struct {
	// SampleRate is the sample rate in Hz, or 0 when the stream does not give one.
	SampleRate int
	// Channels is the number of channels.
	Channels int
	// BitDepth is the number of bits per sample.
	BitDepth int
}

// Stats counts what decoding a stream has met.
//
// Damage never ends a stream. Resyncs and Silenced say what it cost.
type Stats struct {
	// Frames is the number of frames decoded.
	Frames int64
	// Resyncs is the number of times that bytes which are not a whole frame were passed over to reach
	// the next one.
	Resyncs int64
	// Silenced is the number of samples given as silence in the place of damaged and missing frames.
	Silenced int64
}

// Errors of opening a stream and of seeking.
var (
	// ErrNoStream means that a reader holds no FLAC stream.
	ErrNoStream = errors.New("no FLAC stream")
	// ErrNotSeekable means that the decoder is not from [Open].
	ErrNotSeekable = errors.New("stream cannot seek")
	// ErrOutOfRange means that a sample to seek to is not in the stream.
	ErrOutOfRange = errors.New("sample outside the stream")
)

// Open opens a file for decoding from its start, and finds its length.
//
// It finds the audio as [OpenStream] does. The length comes from the frames, since STREAMINFO can be wrong. The
// decoder does not close src.
//
// Parameters:
//   - ctx: cancels the search for the first frame and for the end of the stream.
//   - src: the file.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the file ends inside its metadata, a read or
//     seek error, or the context's error.
func Open(ctx context.Context, src io.ReadSeeker) (*Decoder, error) {
	size, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek stream: %w", err)
	}

	decoder := new(Decoder)

	decoder.source.input = input{reader: src, ctx: ctx, file: src, offset: 0, size: size}
	decoder.source.moved = true

	err = decoder.start(ctx)
	if err != nil {
		return nil, err
	}

	err = decoder.measure(ctx)
	if err != nil {
		return nil, err
	}

	err = decoder.rewind(ctx)
	if err != nil {
		return nil, err
	}

	// Another stream can change both while it plays. A seek goes back to what they are now.
	decoder.position.found, decoder.position.proven = decoder.position.step, decoder.position.settled

	return decoder, nil
}

// OpenStream opens a stream for decoding. It can be a native stream or the first FLAC stream in an Ogg file.
//
// It reads STREAMINFO, steps over the other metadata and decodes the first frame. A stream with no
// metadata starts at its first whole frame, and so does one whose metadata leads into the audio.
// The stream can start after other bytes. The decoder does not close src.
//
// Parameters:
//   - ctx: cancels the search for the first frame.
//   - src: the stream.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the stream ends inside the metadata, a read error, or
//     the context's error.
func OpenStream(ctx context.Context, src io.Reader) (*Decoder, error) {
	decoder := new(Decoder)

	decoder.source.input = input{reader: src, ctx: ctx, file: nil, offset: 0, size: 0}

	err := decoder.start(ctx)
	if err != nil {
		return nil, err
	}

	return decoder, nil
}

// Info describes the audio, which is the same in the whole stream.
//
// The frames decide, since STREAMINFO can be wrong. STREAMINFO describes a stream with no frames.
//
// Returns:
//   - Info: the sample rate, the number of channels and the bit depth.
func (d *Decoder) Info() Info {
	return d.info
}

// Len returns the length of the stream that a file starts with.
//
// It counts each group of channels as one sample. Only [Open] finds it.
//
// Read gives more samples than that in two cases. Another stream of the same format can follow, as where one file
// follows another. The stream can also repeat some of its frames, as where a download has started again.
//
// Returns:
//   - int64: the number of samples from the start of the stream to its end.
//   - bool: whether the length is known, which is true for a decoder from [Open].
func (d *Decoder) Len() (int64, bool) {
	return d.limit.sample, d.source.input.file != nil
}

// Position returns the index of the sample that Read gives next.
//
// It counts each group of channels as one sample. The frames say where they belong, so a stream that
// is joined midway starts at the index that its first frame gives. Where another stream follows, the index
// starts again with its numbers.
//
// Returns:
//   - int64: the index, from 0 for the first sample of the stream.
func (d *Decoder) Position() int64 {
	return d.position.next - d.block.left()
}

// Read decodes the next samples into dst.
//
// Samples are interleaved. Each group holds one sample of every channel, in the order of the
// stream's channels. Read fills dst with whole groups and gives fewer only when the stream ends or a
// read fails. It leaves the rest of a dst that does not divide into groups alone.
//
// Samples keep the stream's bit depth, so a 16-bit stream gives values from -32768 to 32767.
//
// Damaged and missing frames give silence of the same length, so every later sample keeps its place.
// One gap gives silence for at most 5 seconds and at most 50 blocks. [Decoder.Position] then skips
// the rest of the gap.
//
// Read goes on with another stream that follows in the same format. It ends where the sample rate, the
// number of channels or the bit depth changes. After a read error, the next Read goes on from the same
// place.
//
// Parameters:
//   - dst: where the samples go. It needs room for one group.
//
// Returns:
//   - int: the number of samples decoded, counting every channel.
//   - error: [io.EOF] after the last sample, unwrapped, or [io.ErrUnexpectedEOF] when the stream ends
//     inside a frame or before the length that STREAMINFO gives. [io.ErrShortBuffer] when dst is too
//     small for a group, or a read error.
func (d *Decoder) Read(dst []int32) (int, error) {
	if len(dst) < d.info.Channels {
		return 0, io.ErrShortBuffer
	}

	decoded := 0

	for len(dst)-decoded >= d.info.Channels {
		if d.block.left() == 0 {
			err := d.advance(context.Background(), -1)
			if err != nil {
				return decoded, err
			}

			if d.block.left() == 0 {
				break
			}
		}

		decoded += d.block.interleave(dst[decoded:], d.info.Channels)
	}

	if decoded == 0 {
		return 0, d.end
	}

	return decoded, nil
}

// Seek moves to a sample, so that Read gives it next.
//
// The samples Read gives from there are those that a Read from the start gives. A seek into the part
// of a gap that Read skips moves to the next sample that Read gives. Seeking to the length that
// [Decoder.Len] gives moves to the end, and Read can go on past it as described there. When another stream
// follows in the file, an index still names a sample of the first one. So it does when a damaged file holds
// frames of another stream between those of its own.
//
// It uses the seek table when there is one and searches the file otherwise. It relies on frames that
// it has decoded, never on the seek table alone. The first seek that finds such damage reads the whole file.
// When a seek fails, the decoder stays where it was.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample. It counts each group of channels as one sample.
//
// Returns:
//   - error: [ErrNotSeekable], [ErrOutOfRange], a read or seek error, or the context's error.
func (d *Decoder) Seek(ctx context.Context, sample int64) error {
	if d.source.input.file == nil {
		return ErrNotSeekable
	}

	if sample < 0 || sample > d.limit.sample {
		return fmt.Errorf("seek to sample %d of %d: %w", sample, d.limit.sample, ErrOutOfRange)
	}

	before := *d

	d.block, d.spare = d.spare, d.block

	err := d.find(ctx, sample)
	if err != nil {
		end := place{offset: before.source.end, sample: unknown, stream: before.source.stream}

		// Only the bytes at hand, the spare block and what is known of the file differ from before.
		before.source, before.spare, before.parts = d.source, d.block, d.parts

		*d = before

		d.source.moveTo(end)
	}

	return err
}

// Stats returns the counts of what decoding has met since the stream was opened.
//
// What comes before the sample that a seek goes to is not counted.
//
// Returns:
//   - Stats: the counts.
func (d *Decoder) Stats() Stats {
	return d.stats
}
