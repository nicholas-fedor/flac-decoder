// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

// code is what one value of the block size bits or the sample rate bits stands for.
type code struct {
	// value is the block size or sample rate, or the unit of one stored after the coded number.
	value int
	// width is the size in bytes of the stored number, or 0 when there is none.
	width int
}

// channelLayout is what one value of the channels bits stands for.
type channelLayout struct {
	// channels is the number of channels.
	channels int
	// decorrelation is how the channels are stored.
	decorrelation Decorrelation
}

// reserved stands for a reserved or forbidden value of the bits, which no header has.
const reserved = -1

// blockSizes maps the block size bits to a block size.
//
// A stored block size is one less than the real one.
var blockSizes = [16]code{
	{reserved, 0},
	{192, 0},
	{576, 0},
	{1152, 0},
	{2304, 0},
	{4608, 0},
	{1, 1},
	{1, 2},
	{256, 0},
	{512, 0},
	{1024, 0},
	{2048, 0},
	{4096, 0},
	{8192, 0},
	{16384, 0},
	{32768, 0},
}

// sampleRates maps the sample rate bits to a sample rate in Hz, or to 0 when only STREAMINFO gives
// it.
var sampleRates = [16]code{
	{0, 0},
	{88200, 0},
	{176400, 0},
	{192000, 0},
	{8000, 0},
	{16000, 0},
	{22050, 0},
	{24000, 0},
	{32000, 0},
	{44100, 0},
	{48000, 0},
	{96000, 0},
	{1000, 1},
	{1, 2},
	{10, 2},
	{reserved, 0},
}

// bitDepths maps the bit depth bits to a bit depth, or to 0 when only STREAMINFO gives it.
var bitDepths = [8]int{0, 8, 12, reserved, 16, 20, 24, 32}

// layouts maps the channels bits to a number of channels and how they are stored.
var layouts = [16]channelLayout{
	{1, Independent},
	{2, Independent},
	{3, Independent},
	{4, Independent},
	{5, Independent},
	{6, Independent},
	{7, Independent},
	{8, Independent},
	{2, LeftSide},
	{2, SideRight},
	{2, MidSide},
	{reserved, 0},
	{reserved, 0},
	{reserved, 0},
	{reserved, 0},
	{reserved, 0},
}
