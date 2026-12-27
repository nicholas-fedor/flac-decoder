// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"encoding/binary"
	"slices"
)

// Header holds the raw field values of a frame header.
type Header struct {
	// Stored is the uncommon block size and the uncommon sample rate, as the stream stores them.
	Stored []byte
	// Number is the coded number.
	Number uint64
	// BlockSize is the four block size bits.
	BlockSize byte
	// SampleRate is the four sample rate bits.
	SampleRate byte
	// Channels is the four channels bits.
	Channels byte
	// BitDepth is the three bit depth bits.
	BitDepth byte
	// Variable sets the blocking strategy bit.
	Variable bool
}

// Block size bits.
const (
	// BlockSize8 is the block size bits of a block size stored in 8 bits.
	BlockSize8 = 0x6
	// BlockSize16 is the block size bits of a block size stored in 16 bits.
	BlockSize16 = 0x7
	// BlockSize4096 is the block size bits of 4096 samples.
	BlockSize4096 = 0xc
)

// Sample rate bits.
const (
	// SampleRate44100 is the sample rate bits of 44.1 kHz.
	SampleRate44100 = 0x9
	// SampleRateKilohertz is the sample rate bits of a sample rate stored in kHz in 8 bits.
	SampleRateKilohertz = 0xc
	// SampleRateHertz is the sample rate bits of a sample rate stored in Hz in 16 bits.
	SampleRateHertz = 0xd
	// SampleRateTens is the sample rate bits of a sample rate stored in tens of Hz in 16 bits.
	SampleRateTens = 0xe
)

// Channels bits.
const (
	// Mono is the channels bits of one channel.
	Mono = 0x0
	// Stereo is the channels bits of two channels, each stored as it is.
	Stereo = 0x1
	// LeftSide is the channels bits of left-side stereo.
	LeftSide = 0x8
	// SideRight is the channels bits of side-right stereo.
	SideRight = 0x9
	// MidSide is the channels bits of mid-side stereo.
	MidSide = 0xa
)

// BitDepth16 is the bit depth bits of 16 bits per sample.
const BitDepth16 = 0x4

// The bytes of a header.
const (
	// syncCode is the first two bytes, with the blocking strategy bit clear.
	syncCode = 0xfff8
	// halfByte is the shift of the upper four bits of a byte.
	halfByte = 4
	// maxNumberSize is the size in bytes of the largest coded number.
	maxNumberSize = 7
	// maxNumberLead is the first byte of a coded number of that size.
	maxNumberLead = 0xfe
	// continuation starts every byte of a coded number after the first.
	continuation = 0x80
	// continuationBits is the number of bits each byte of a coded number after the first holds.
	continuationBits = 6
)

// LongHeader returns the header of a frame of 65,535 samples in 8 channels, the most that a frame can hold.
//
// Parameters:
//   - number: the coded number.
//
// Returns:
//   - Header: the header, at 44.1 kHz with 16 bits per sample.
func LongHeader(number uint64) Header {
	return Header{
		Stored: []byte{0xff, 0xfe}, Number: number, BlockSize: BlockSize16, SampleRate: SampleRate44100,
		Channels: LeftSide - 1, BitDepth: BitDepth16, Variable: false,
	}
}

// LongStart encodes the start of the frame that [LongHeader] describes. The rest of the frame is missing.
//
// Parameters:
//   - number: the coded number.
//
// Returns:
//   - []byte: the header, and the byte that gives the type of the first channel.
func LongStart(number uint64) []byte {
	return append(LongHeader(number).Bytes(), Verbatim<<1)
}

// Bytes encodes the header.
//
// Returns:
//   - []byte: the header with its CRC-8.
func (h Header) Bytes() []byte {
	sync := uint16(syncCode)
	if h.Variable {
		sync |= 1
	}

	out := binary.BigEndian.AppendUint16(nil, sync)

	out = append(out, h.BlockSize<<halfByte|h.SampleRate, h.Channels<<halfByte|h.BitDepth<<1)
	out = append(out, CodedNumber(h.Number)...)
	out = append(out, h.Stored...)

	return append(out, CRC8(out))
}

// Frame builds a frame with the header and the bytes given for its audio.
//
// Parameters:
//   - audio: the bytes between the header and the CRC-16.
//
// Returns:
//   - []byte: the frame with its CRC-16.
func (h Header) Frame(audio []byte) []byte {
	out := slices.Concat(h.Bytes(), audio)

	return binary.BigEndian.AppendUint16(out, CRC16(out))
}

// CodedNumber encodes a frame or sample number in the fewest bytes that hold it.
//
// Parameters:
//   - number: the number, of at most 36 bits.
//
// Returns:
//   - []byte: the coded number.
func CodedNumber(number uint64) []byte {
	if number < continuation {
		return []byte{byte(number)}
	}

	// A code of 2 to 7 bytes holds 5 more bits for each byte after the first, plus 6.
	size := 2
	for number>>(5*size+1) != 0 {
		size++
	}

	last := size - 1
	out := []byte{byte(maxNumberLead<<(maxNumberSize-size)) | byte(number>>(last*continuationBits)&byteMask)}

	for at := last - 1; at >= 0; at-- {
		out = append(out, continuation|byte(number>>(at*continuationBits)&(1<<continuationBits-1)))
	}

	return out
}
