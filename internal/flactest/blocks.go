// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"encoding/binary"
	"slices"
)

// Block holds the raw field values of a metadata block.
type Block struct {
	// Body is what follows the header.
	Body []byte
	// Type is the block type.
	Type byte
	// Last sets the last-block flag.
	Last bool
}

// StreamInfo holds the raw field values of a STREAMINFO block.
type StreamInfo struct {
	// Samples is the number of samples per channel.
	Samples uint64
	// MinFrameSize is the minimum frame size.
	MinFrameSize uint32
	// MaxFrameSize is the maximum frame size.
	MaxFrameSize uint32
	// SampleRate is the sample rate.
	SampleRate uint32
	// MinBlockSize is the minimum block size.
	MinBlockSize uint16
	// MaxBlockSize is the maximum block size.
	MaxBlockSize uint16
	// Channels is the number of channels minus 1.
	Channels byte
	// BitDepth is the bit depth minus 1.
	BitDepth byte
	// MD5 is the MD5 of the audio.
	MD5 [16]byte
}

// SeekPoint holds the raw field values of a seek point.
type SeekPoint struct {
	// Sample is the first sample of the frame.
	Sample uint64
	// Offset is the offset of the frame.
	Offset uint64
	// BlockSize is the number of samples in the frame.
	BlockSize uint16
}

// ID3v2 holds the fields of an ID3v2 tag.
type ID3v2 struct {
	// Body is the size of the tag in bytes without its header and footer.
	Body int
	// Footer adds a footer.
	Footer bool
}

// Block types.
const (
	// TypeStreamInfo is the type of a STREAMINFO block.
	TypeStreamInfo = 0
	// TypePadding is the type of a padding block.
	TypePadding = 1
	// TypeApplication is the type of an application block.
	TypeApplication = 2
	// TypeSeekTable is the type of a seek table block.
	TypeSeekTable = 3
	// TypeVorbisComment is the type of a Vorbis comment block.
	TypeVorbisComment = 4
	// TypeCueSheet is the type of a cue sheet block.
	TypeCueSheet = 5
	// TypePicture is the type of a picture block.
	TypePicture = 6
)

// Marker starts a stream.
const Marker = "fLaC"

// Placeholder is the sample of a placeholder seek point.
const Placeholder = 0xffffffffffffffff

// Fields of a block header and of the 64 bits that describe the format in STREAMINFO.
const (
	// lastShift is the shift of the last-block flag.
	lastShift = 31
	// typeShift is the shift of the block type.
	typeShift = 24
	// sampleRateShift is the shift of the sample rate.
	sampleRateShift = 44
	// channelsShift is the shift of the number of channels.
	channelsShift = 41
	// bitDepthShift is the shift of the bit depth.
	bitDepthShift = 36
)

// ID3v2 tags.
const (
	// id3Version is the version, revision and flags of a tag without a footer.
	id3Version = "\x04\x00\x00"
	// id3FooterVersion is the version, revision and flags of a tag with a footer.
	id3FooterVersion = "\x04\x00\x10"
	// synchsafeBits is the number of bits each byte of a synchsafe integer holds.
	synchsafeBits = 7
	// synchsafeSize is the number of bytes in a synchsafe integer.
	synchsafeSize = 4
)

// Stream builds the start of a stream, from its marker to its last metadata block.
//
// Parameters:
//   - blocks: the blocks, of which the final one gets the last-block flag.
//
// Returns:
//   - []byte: the marker and the blocks.
func Stream(blocks ...Block) []byte {
	out := []byte(Marker)

	for at, block := range blocks {
		block.Last = at == len(blocks)-1
		out = append(out, block.Bytes()...)
	}

	return out
}

// Bytes encodes the block.
//
// Returns:
//   - []byte: the block's header and body.
func (b Block) Bytes() []byte {
	header := uint32(b.Type)<<typeShift | uint32(len(b.Body)) //nolint:gosec // A body is below 16 MiB.
	if b.Last {
		header |= 1 << lastShift
	}

	return slices.Concat(binary.BigEndian.AppendUint32(nil, header), b.Body)
}

// Bytes encodes the body of the block.
//
// Returns:
//   - []byte: the body.
func (s StreamInfo) Bytes() []byte {
	out := binary.BigEndian.AppendUint16(nil, s.MinBlockSize)

	out = binary.BigEndian.AppendUint16(out, s.MaxBlockSize)
	out = append(out, binary.BigEndian.AppendUint32(nil, s.MinFrameSize)[1:]...)
	out = append(out, binary.BigEndian.AppendUint32(nil, s.MaxFrameSize)[1:]...)
	out = binary.BigEndian.AppendUint64(out, uint64(s.SampleRate)<<sampleRateShift|
		uint64(s.Channels)<<channelsShift|uint64(s.BitDepth)<<bitDepthShift|s.Samples)

	return append(out, s.MD5[:]...)
}

// Bytes encodes the seek point.
//
// Returns:
//   - []byte: the seek point.
func (p SeekPoint) Bytes() []byte {
	out := binary.BigEndian.AppendUint64(nil, p.Sample)

	out = binary.BigEndian.AppendUint64(out, p.Offset)

	return binary.BigEndian.AppendUint16(out, p.BlockSize)
}

// Bytes encodes the tag with a body of zeros.
//
// Returns:
//   - []byte: the tag's header, body and footer.
func (t ID3v2) Bytes() []byte {
	version := id3Version
	if t.Footer {
		version = id3FooterVersion
	}

	fields := []byte(version)
	for at := synchsafeSize - 1; at >= 0; at-- {
		fields = append(fields, byte(t.Body>>(at*synchsafeBits)&(1<<synchsafeBits-1)))
	}

	out := slices.Concat([]byte("ID3"), fields, make([]byte, t.Body))
	if t.Footer {
		out = slices.Concat(out, []byte("3DI"), fields)
	}

	return out
}
