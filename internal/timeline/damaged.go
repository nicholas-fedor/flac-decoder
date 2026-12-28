// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"cmp"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// damaged is what the headers of damaged frames show between two whole frames, or before the first one.
//
// Only a later whole frame can show whether the numbers count frames or samples, so it holds what both would mean.
type damaged struct {
	// numbers is the coded numbers of the frames.
	numbers spans
	// samples is the samples of the frames when the numbers count samples.
	samples spans
	// likely is the same without the samples of a block beyond the maximum size in STREAMINFO.
	likely spans
	// rising is the frames whose numbers rise.
	rising row
	// before is the same without the last of them, whose number can be wrong.
	before row
}

// row is damaged frames in the order of their numbers. After the first whole frame, an index stands for each number.
type row struct {
	// some reports whether there are any.
	some bool
	// first is the coded number of the first frame.
	first int64
	// audio is the number of bytes between the metadata and the first frame.
	audio int64
	// number is the coded number of the last frame.
	number int64
}

// follow puts a damaged frame in the order of the numbers.
//
// When its number is not above that of the frame before it, one of the two can be wrong. The frame takes the place of
// that one when it fits there. Otherwise it is a repeat or has a wrong number, and stays out.
//
// Parameters:
//   - number: the coded number of the frame. After the first whole frame, it is the index of the first sample instead.
//   - audio: the number of bytes between the metadata and the frame.
//
// Returns:
//   - bool: whether it has a place there.
func (d *damaged) follow(number, audio int64) bool {
	// A repeat has the place of the first copy, which has fewer bytes before it.
	if d.rising.some && number == d.rising.number {
		return true
	}

	earlier, fits := d.upTo(number)
	if !fits {
		return false
	}

	d.before = earlier

	if !earlier.some {
		earlier = row{some: true, first: number, audio: audio, number: number}
	}

	earlier.number = number
	d.rising = earlier

	return true
}

// note notes that a damaged frame was seen. A repeat shows nothing more.
//
// Parameters:
//   - header: the frame's header.
//   - largest: the maximum block size in STREAMINFO, or 0 when that is unknown.
func (d *damaged) note(header frame.Header, largest int) {
	d.samples = d.samples.with(header.Number, int64(header.BlockSize))
	d.likely = d.likely.with(header.Number, int64(min(header.BlockSize, cmp.Or(largest, header.BlockSize))))

	// The number of a marked frame always counts samples.
	if !header.Variable {
		d.numbers = d.numbers.with(header.Number, 1)
	}
}

// upTo returns the frames in order that come before another frame.
//
// Parameters:
//   - number: the coded number of that frame.
//
// Returns:
//   - row: the frames, without the last one when its number is too high. There are none when the number of the last but
//     one is too high as well.
//   - bool: whether the frame can come after them, or be the first one.
func (d *damaged) upTo(number int64) (row, bool) {
	for _, earlier := range []row{d.rising, d.before} {
		if !earlier.some || earlier.number < number {
			return earlier, true
		}
	}

	var none row

	return none, false
}

// held returns how many samples the damaged frames hold from one index up to another one.
//
// The size of a block can be as wrong as a number, so a frame counts for no more samples than a block of the maximum
// size. A maximum that is unknown limits nothing, and neither does one below the size of a whole block.
//
// Parameters:
//   - header: the header of a frame whose number counts the same as theirs.
//   - whole: the size of the whole block after them, or 0 while none has come.
//   - from: the index of the first sample.
//   - end: the index after the last one.
//
// Returns:
//   - int64: the number of samples.
func (p *Position) held(header frame.Header, whole int, from, end int64) int64 {
	if p.Step.CountsFrames(header) {
		unit := p.Step.Unit(header)

		// A number belongs to the range when its first sample does.
		return p.seen.numbers.between((from+unit-1)/unit, (end+unit-1)/unit) * unit
	}

	if p.Largest < max(whole, p.Last.BlockSize) {
		return p.seen.samples.between(from, end)
	}

	return p.seen.likely.between(from, end)
}
