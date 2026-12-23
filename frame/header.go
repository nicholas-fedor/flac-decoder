// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import "errors"

// Decorrelation is how the two channels of a stereo frame are stored.
type Decorrelation uint8

// Header is a parsed frame header.
type Header struct {
	// Number is the coded number.
	//
	// It counts samples when Variable is set, and frames otherwise. [Header.FirstSample] describes an
	// exception.
	Number int64
	// SampleRate is the sample rate in Hz, or 0 when the header does not give one.
	SampleRate int
	// BlockSize is the number of samples per channel.
	BlockSize int
	// Channels is the number of channels.
	Channels int
	// BitDepth is the number of bits per sample, or 0 when only STREAMINFO gives it.
	BitDepth int
	// Size is the size of the header in bytes, its CRC-8 included.
	Size int
	// Decorrelation is how the channels are stored.
	Decorrelation Decorrelation
	// Variable reports whether the header says that the block size can change from frame to frame.
	Variable bool
}

// Stereo decorrelations.
const (
	// Independent means that each channel is stored as it is.
	Independent Decorrelation = iota + 1
	// LeftSide means that the left channel and the difference between left and right are stored.
	LeftSide
	// SideRight means that the difference between left and right and the right channel are stored.
	SideRight
	// MidSide means that the average of left and right and their difference are stored.
	MidSide
)

// MaxHeaderSize is the size in bytes of the largest frame header.
const MaxHeaderSize = 16

// MaxBlockSize is the most samples a frame holds for each channel.
const MaxBlockSize = 65535

// The first two bytes of a header.
const (
	// syncFirst is the first byte, eight bits of the sync code.
	syncFirst = 0xff
	// syncSecond is the second byte of a fixed block size stream, the other seven bits of the sync
	// code.
	syncSecond = 0xf8
	// variableBit is the blocking strategy bit in the second byte.
	variableBit = 0x01
)

// Fields of the third and fourth bytes.
const (
	// highShift is the shift of the block size bits and the channels bits.
	highShift = 4
	// lowBits masks the sample rate bits.
	lowBits = 0xf
	// depthShift is the shift of the bit depth bits.
	depthShift = 1
	// depthBits masks the shifted bit depth bits.
	depthBits = 0x7
	// reservedBit is the reserved bit of the fourth byte.
	reservedBit = 0x01
)

// Offsets in the header.
const (
	// codesAt is the offset of the block size bits and the sample rate bits.
	codesAt = 2
	// layoutAt is the offset of the channels bits and the bit depth bits.
	layoutAt = 3
	// numberAt is the offset of the coded number.
	numberAt = 4
)

// maxFrameNumber is the largest number that can count frames.
const maxFrameNumber = 1<<31 - 1

// byteBits is the number of bits in a byte.
const byteBits = 8

// Errors of [Parse].
var (
	// ErrNoHeader means that the bytes do not start with a valid frame header.
	ErrNoHeader = errors.New("no frame header")
	// ErrShortHeader means that the bytes end before the frame header they start with.
	ErrShortHeader = errors.New("frame header cut short")
)

// Parse parses the frame header at the start of head.
//
// Audio data can hold a valid header by chance, so a header alone does not prove a frame.
//
// Parameters:
//   - head: the bytes, of which at most the first [MaxHeaderSize] are read.
//
// Returns:
//   - Header: the header.
//   - error: [ErrNoHeader], or [ErrShortHeader] when head ends before the header does.
func Parse(head []byte) (Header, error) {
	var none Header

	err := checkCodes(head)
	if err != nil {
		return none, err
	}

	number, width, err := parseNumber(head[numberAt:])
	if err != nil {
		return none, err
	}

	blockSize, sampleRate := blockSizes[head[codesAt]>>highShift], sampleRates[head[codesAt]&lowBits]
	layout := layouts[head[layoutAt]>>highShift]
	blockSizeAt := numberAt + width
	sampleRateAt := blockSizeAt + blockSize.width
	crcAt := sampleRateAt + sampleRate.width

	if len(head) <= crcAt {
		return none, ErrShortHeader
	}

	if crc8(head[:crcAt]) != head[crcAt] {
		return none, ErrNoHeader
	}

	parsed := Header{
		Number:        number,
		SampleRate:    sampleRate.value,
		BlockSize:     blockSize.value,
		Channels:      layout.channels,
		BitDepth:      bitDepths[head[layoutAt]>>depthShift&depthBits],
		Size:          crcAt + 1,
		Decorrelation: layout.decorrelation,
		Variable:      head[1]&variableBit != 0,
	}

	if blockSize.width > 0 {
		parsed.BlockSize = stored(head[blockSizeAt:sampleRateAt]) + 1
	}

	if sampleRate.width > 0 {
		parsed.SampleRate = stored(head[sampleRateAt:crcAt]) * sampleRate.value
	}

	if parsed.BlockSize > MaxBlockSize {
		return none, ErrNoHeader
	}

	return parsed, nil
}

// FirstSample returns the index in the stream of the frame's first sample.
//
// Some old streams change their block size and leave Variable clear. STREAMINFO then gives a minimum
// block size below the maximum. Number counts samples in such a stream, so use it as the index
// instead. FirstSample does so when Number has more than 31 bits, since no frame number has.
//
// Parameters:
//   - blockSize: the block size of every frame but the last in a fixed block size stream. It has no
//     effect when the header's Variable is set.
//
// Returns:
//   - int64: the index, which counts each group of channels as one sample.
func (h Header) FirstSample(blockSize int) int64 {
	if h.Variable || h.Number > maxFrameNumber {
		return h.Number
	}

	return h.Number * int64(blockSize)
}

// checkCodes checks the bytes before the coded number for the sync code and for reserved and
// forbidden values.
//
// Parameters:
//   - head: the bytes from the header onward.
//
// Returns:
//   - error: [ErrNoHeader], or [ErrShortHeader] when head ends before the coded number starts.
func checkCodes(head []byte) error {
	for at, part := range head[:min(numberAt, len(head))] {
		if !validCodes(at, part) {
			return ErrNoHeader
		}
	}

	if len(head) <= numberAt {
		return ErrShortHeader
	}

	return nil
}

// validCodes reports whether one of the four bytes before the coded number holds valid values.
//
// Parameters:
//   - at: the offset of the byte in the header.
//   - part: the byte.
//
// Returns:
//   - bool: false for a wrong sync code and for a reserved or forbidden value.
func validCodes(at int, part byte) bool {
	switch at {
	case 0:
		return part == syncFirst
	case 1:
		return part&^variableBit == syncSecond
	case codesAt:
		return blockSizes[part>>highShift].value != reserved && sampleRates[part&lowBits].value != reserved
	default:
		return layouts[part>>highShift].channels != reserved && bitDepths[part>>depthShift&depthBits] != reserved &&
			part&reservedBit == 0
	}
}

// stored reads a number stored after the coded number, most significant byte first.
//
// Parameters:
//   - field: the bytes of the number.
//
// Returns:
//   - int: the number.
func stored(field []byte) int {
	value := 0
	for _, part := range field {
		value = value<<byteBits | int(part)
	}

	return value
}
