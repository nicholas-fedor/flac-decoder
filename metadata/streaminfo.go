// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"encoding/binary"
	"fmt"
)

// StreamInfo describes the audio of a whole stream.
//
// Its values are what the stream claims. The frames can contradict them.
type StreamInfo struct {
	// Samples is the number of samples per channel, or 0 when it is unknown.
	Samples int64
	// MinBlockSize is the smallest number of samples per channel in a frame, the last one excluded.
	MinBlockSize int
	// MaxBlockSize is the largest number of samples per channel in a frame.
	MaxBlockSize int
	// MinFrameSize is the size of the smallest frame in bytes, or 0 when it is unknown.
	MinFrameSize int
	// MaxFrameSize is the size of the largest frame in bytes, or 0 when it is unknown.
	MaxFrameSize int
	// SampleRate is the sample rate in Hz, or 0 when the stream does not hold audio.
	SampleRate int
	// Channels is the number of channels.
	Channels int
	// BitDepth is the number of bits per sample.
	BitDepth int
	// MD5 is the MD5 of the unencoded audio, or all zeros when it is unknown.
	MD5 [16]byte
}

// Offsets in the body of a STREAMINFO block.
const (
	// maxBlockSizeAt is the offset of the maximum block size, which follows the minimum.
	maxBlockSizeAt = 2
	// minFrameSizeAt is the offset of the minimum frame size.
	minFrameSizeAt = 4
	// maxFrameSizeAt is the offset of the maximum frame size.
	maxFrameSizeAt = 7
	// formatAt is the offset of 64 bits that hold the sample rate, the number of channels, the bit
	// depth and the number of samples.
	formatAt = 10
	// md5At is the offset of the MD5.
	md5At = 18
	// streamInfoSize is the size of the body in bytes.
	streamInfoSize = 34
)

// Fields of the 64 bits that describe the format.
const (
	// sampleRateShift is the shift of the sample rate, which takes the bits above.
	sampleRateShift = 44
	// channelsShift is the shift of the number of channels minus 1.
	channelsShift = 41
	// channelsBits masks the shifted number of channels.
	channelsBits = 0x7
	// bitDepthShift is the shift of the bit depth minus 1.
	bitDepthShift = 36
	// bitDepthBits masks the shifted bit depth.
	bitDepthBits = 0x1f
	// samplesBits masks the number of samples.
	samplesBits = 1<<bitDepthShift - 1
)

// frameSizeShift is the shift that leaves the first 24 of 32 bits.
const frameSizeShift = 8

// ParseStreamInfo parses the body of a STREAMINFO block.
//
// Parameters:
//   - body: the block's body.
//
// Returns:
//   - StreamInfo: what the block says.
//   - error: [ErrMalformed] when body holds fewer than 34 bytes.
func ParseStreamInfo(body []byte) (StreamInfo, error) {
	if len(body) < streamInfoSize {
		var none StreamInfo

		return none, fmt.Errorf("parse STREAMINFO block of %d bytes: %w", len(body), ErrMalformed)
	}

	format := binary.BigEndian.Uint64(body[formatAt:])

	return StreamInfo{
		Samples:      int64(format & samplesBits),
		MinBlockSize: int(binary.BigEndian.Uint16(body)),
		MaxBlockSize: int(binary.BigEndian.Uint16(body[maxBlockSizeAt:])),
		MinFrameSize: int(binary.BigEndian.Uint32(body[minFrameSizeAt:]) >> frameSizeShift),
		MaxFrameSize: int(binary.BigEndian.Uint32(body[maxFrameSizeAt:]) >> frameSizeShift),
		SampleRate:   int(format >> sampleRateShift),
		Channels:     int(format>>channelsShift&channelsBits) + 1,
		BitDepth:     int(format>>bitDepthShift&bitDepthBits) + 1,
		MD5:          [16]byte(body[md5At:streamInfoSize]),
	}, nil
}
