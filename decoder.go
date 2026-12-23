// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Decoder decodes a FLAC stream into samples.
//
// It is not safe for concurrent use.
type Decoder struct {
	// end is how the stream ended, or nil while it goes on.
	end error
	// reader reads the bits of a frame.
	reader bits.Reader
	// block holds the samples of the frame decoded last.
	block block
	// source holds the bytes from the next frame onward.
	source source
	// streamInfo describes the stream, or is the zero StreamInfo when the stream does not.
	streamInfo metadata.StreamInfo
	// info describes the audio, or is the zero Info before the first frame.
	info Info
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

// Parts of a frame.
const (
	// syncSize is the number of bytes that hold the sync code of a header.
	syncSize = 2
	// crcWidth is the number of bits in the CRC-16 that ends a frame.
	crcWidth = 16
)

// ErrNoStream means that a reader holds no FLAC stream.
var ErrNoStream = errors.New("no FLAC stream")

// Errors of a frame as a whole.
var (
	// errMismatch means that a frame does not match its CRC-16.
	errMismatch = errors.New("wrong CRC-16")
	// errNoBitDepth means that neither the frame's header nor STREAMINFO gives the bit depth.
	errNoBitDepth = errors.New("unknown bit depth")
)

// Open opens a file for decoding from its start.
//
// It finds the audio as [OpenStream] does. When the metadata does not lead to a frame, such as when a
// block has a wrong size, it searches the whole file for the first one. The decoder does not close
// src.
//
// Parameters:
//   - ctx: cancels the search for the first frame.
//   - src: the file.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the file ends inside its metadata, a read or
//     seek error, or the context's error.
func Open(ctx context.Context, src io.ReadSeeker) (*Decoder, error) {
	_, err := src.Seek(0, io.SeekStart)
	if err != nil {
		return nil, fmt.Errorf("seek stream: %w", err)
	}

	blocks, damage := metadata.Read(src, metadata.TypeStreamInfo)
	if damage == nil {
		blocks.Excess, err = io.ReadAll(io.LimitReader(src, frame.MaxHeaderSize))
		if err != nil {
			return nil, fmt.Errorf("open stream: %w", err)
		}
	}

	// A wrong size can lead to bytes in the audio that read as the last block. Only a frame right
	// after the metadata shows that no size was wrong.
	_, err = frame.Parse(blocks.Excess)
	if damage != nil || err != nil {
		_, err = src.Seek(0, io.SeekStart)
		if err != nil {
			return nil, fmt.Errorf("seek stream: %w", err)
		}

		blocks.Excess = nil
	}

	return start(ctx, src, &blocks, damage)
}

// OpenStream opens a stream for decoding.
//
// It reads STREAMINFO, steps over the other metadata and decodes the first frame. A stream with no
// metadata, or with metadata that leads into the audio, starts at the first whole frame after that.
// The decoder does not close src.
//
// Parameters:
//   - ctx: cancels the search for the first frame.
//   - src: the stream.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the metadata leads past the end of the stream,
//     a read error, or the context's error.
func OpenStream(ctx context.Context, src io.Reader) (*Decoder, error) {
	blocks, damage := metadata.Read(src, metadata.TypeStreamInfo)

	return start(ctx, src, &blocks, damage)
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

// Read decodes the next samples into dst.
//
// Samples are interleaved. Each group holds one sample of every channel, in the order of the
// stream's channels. Read fills dst with whole groups and gives fewer only when the stream ends or a
// read fails. It leaves the rest of a dst that does not divide into groups alone.
//
// Samples keep the stream's bit depth, so a 16-bit stream gives values from -32768 to 32767.
//
// The stream ends where its sample rate, number of channels or bit depth changes. After a read
// error, the next Read goes on from the same place.
//
// Parameters:
//   - dst: where the samples go. It needs room for one group.
//
// Returns:
//   - int: the number of samples decoded, counting every channel.
//   - error: [io.EOF] after the last sample, unwrapped. [io.ErrUnexpectedEOF] after the last whole
//     frame when the stream ends inside a frame, [io.ErrShortBuffer] when dst is too small for a
//     group, or a read error.
func (d *Decoder) Read(dst []int32) (int, error) {
	if len(dst) < d.info.Channels {
		return 0, io.ErrShortBuffer
	}

	decoded := 0

	for len(dst)-decoded >= d.info.Channels {
		if d.block.left() == 0 {
			err := d.nextBlock(context.Background())

			switch {
			case d.end != nil && decoded > 0:
				return decoded, nil
			case err != nil:
				return decoded, err
			default:
			}
		}

		decoded += d.block.interleave(dst[decoded:])
	}

	return decoded, nil
}

// decodeFrame decodes the frame at the start of the unused bytes into the block, and moves past it.
//
// A frame whose audio differs in kind from that of the frames before it ends the stream.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - error: why the bytes are not a whole frame, [io.EOF] when the stream ends inside it, or a read
//     error.
func (d *Decoder) decodeFrame(header frame.Header) error {
	header.SampleRate = cmp.Or(header.SampleRate, d.streamInfo.SampleRate)
	header.BitDepth = cmp.Or(header.BitDepth, d.streamInfo.BitDepth)

	if header.BitDepth == 0 {
		return errNoBitDepth
	}

	d.reader.Reset(d.source.buffer.Bytes(), header.Size, &d.source)

	err := d.block.decode(&d.reader, header)
	if err != nil {
		return err
	}

	d.reader.Align()
	d.reader.Unsigned(crcWidth)

	err = d.reader.Err()
	if err != nil {
		return err //nolint:wrapcheck // The caller tells the errors apart and drops them.
	}

	size := d.reader.Offset()
	if !frame.CheckCRC(d.source.buffer.Bytes()[:size]) {
		return errMismatch
	}

	d.source.buffer.Next(size)

	info := Info{SampleRate: header.SampleRate, Channels: header.Channels, BitDepth: header.BitDepth}
	if d.info.Channels == 0 {
		d.info = info
	}

	if info != d.info {
		d.end = io.EOF
		d.block.drop()
	}

	return nil
}

// nextBlock decodes the next whole frame into the block.
//
// Bytes that are not a whole frame are passed over. A stream that stops inside a frame or its header
// ends with [io.ErrUnexpectedEOF].
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: how the stream ended, a read error, or the context's error.
func (d *Decoder) nextBlock(ctx context.Context) error {
	if d.end != nil {
		return d.end
	}

	end := io.EOF

	for {
		header, err := d.source.findHeader(ctx)

		switch {
		case err == nil:
			err = d.decodeFrame(header)
			if err == nil {
				return d.end
			}

			d.block.drop()
		case !errors.Is(err, io.EOF):
			return err
		case d.source.buffer.Len() < syncSize:
			// A single byte does not show that a frame was cut. An ID3v1 tag can end with the same one.
			d.end = end

			return end
		default:
		}

		if errors.Is(err, errRead) {
			return err
		}

		if errors.Is(err, io.EOF) {
			end = io.ErrUnexpectedEOF
		}

		d.source.buffer.Next(1)
	}
}

// start makes a decoder and decodes the first whole frame.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - src: the stream, from where the search starts.
//   - blocks: the metadata. Its excess bytes come before those of src.
//   - damage: the error that came with the metadata, or nil.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], a read error, the context's error, or damage when the stream ends inside
//     its metadata and no frame is found.
func start(ctx context.Context, src io.Reader, blocks *metadata.Blocks, damage error) (*Decoder, error) {
	short := errors.Is(damage, io.ErrUnexpectedEOF)

	passable := short || errors.Is(damage, metadata.ErrNoMarker) || errors.Is(damage, metadata.ErrMalformed)

	if damage != nil && !passable {
		return nil, fmt.Errorf("open stream: %w", damage)
	}

	decoder := new(Decoder)

	decoder.source.reader = src
	_, _ = decoder.source.buffer.Write(blocks.Excess)

	decoder.streamInfo = blocks.StreamInfo

	err := decoder.nextBlock(ctx)

	switch {
	case err == nil:
		return decoder, nil
	case decoder.end == nil:
		return nil, err
	case short:
		return nil, fmt.Errorf("open stream: %w", damage)
	case blocks.StreamInfo.Channels == 0:
		return nil, ErrNoStream
	default:
	}

	decoder.info = Info{
		SampleRate: blocks.StreamInfo.SampleRate,
		Channels:   blocks.StreamInfo.Channels,
		BitDepth:   blocks.StreamInfo.BitDepth,
	}

	return decoder, nil
}
