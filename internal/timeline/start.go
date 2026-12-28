// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"cmp"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// opening is what the headers of the damaged frames before the first whole frame of the stream show.
type opening struct {
	// rising is the damaged frames whose numbers rise.
	rising row
	// before is the same without the last of them, whose number can be wrong.
	before row
	// number is the lowest coded number.
	number int64
	// audio is the number of bytes between the metadata and the frame with that number.
	audio int64
}

// row is damaged frames in the order of their numbers. Only the first whole frame shows whether the numbers count
// frames or samples, so the row holds what both would mean.
type row struct {
	// number is the coded number of the last frame.
	number int64
	// size is the number of samples in the last frame.
	size int64
	// frames is the number of frames.
	frames int64
	// samples is how many samples the frames before the last one hold when the numbers count samples. Those that two
	// frames share count once.
	samples int64
}

// Sizes that show how many frames the bytes at the start of the audio can have held.
const (
	// bitsPerByte is the number of bits in a byte.
	bitsPerByte = 8
	// quietShare is how many times as large the largest frame can be as a missing one. The first whole frame can be
	// silence, which takes a few bytes, and would make some bytes account for minutes.
	quietShare = 4
	// spread is how many times as many bytes as there are the missing frames can seem to need, since frames differ in
	// size.
	spread = 2
)

// note notes a damaged frame.
//
// When its number is not above that of the frame before it, one of the two can be wrong. The frame takes the place of
// that one when it fits there. Otherwise it is a repeat or has a wrong number, and does not count.
//
// Parameters:
//   - number: the coded number of the frame.
//   - audio: the number of bytes between the metadata and the frame.
//   - size: the number of samples that the frame counts for.
func (o *opening) note(number, audio, size int64) {
	if !o.seen() || number < o.number {
		o.number, o.audio = number, audio
	}

	earlier, fits := o.upTo(number)
	if fits {
		o.before, o.rising = earlier, earlier.with(number, size)
	}
}

// seen reports whether there is a damaged frame.
//
// Returns:
//   - bool: whether there is.
func (o *opening) seen() bool {
	return o.rising.frames > 0
}

// upTo returns the damaged frames that come before another frame.
//
// Parameters:
//   - number: the coded number of that frame.
//
// Returns:
//   - row: the damaged frames, without the last one when its number is too high.
//   - bool: whether the frame can come after them. It cannot when the number of the last but one is too high as well.
func (o *opening) upTo(number int64) (row, bool) {
	for _, earlier := range []row{o.rising, o.before} {
		if earlier.frames == 0 || earlier.number < number {
			return earlier, true
		}
	}

	var none row

	return none, false
}

// shown returns how many samples the frames of the row hold.
//
// Parameters:
//   - step: what the numbers count.
//   - header: the header of the first whole frame, whose number is above those in the row.
//
// Returns:
//   - int64: the number of samples.
func (r row) shown(step Numbering, header frame.Header) int64 {
	if step.CountsFrames(header) {
		return r.frames * step.Unit(header)
	}

	return r.with(header.Number, 0).samples
}

// with returns the row with one more frame.
//
// Parameters:
//   - number: the coded number of the frame, which is above those in the row.
//   - size: the number of samples in the frame.
//
// Returns:
//   - row: the longer row.
func (r row) with(number, size int64) row {
	return row{number: number, size: size, frames: r.frames + 1, samples: r.samples + min(r.size, number-r.number)}
}

// Begin notes where the audio starts, once the first whole frame of the stream has been passed.
//
// A gap before that frame counts as lost frames when it is short enough for frames that are missing without a trace.
// After a longer one, the stream was joined midway or the frame is a foreign one.
//
// Parameters:
//   - index: the index of the first sample that the stream gives, silence included.
func (p *Position) Begin(index int64) {
	p.Lost = index

	if index-p.origin(index) <= p.maxSilence(p.Last) {
		p.Lost = min(p.Start.Sample, index)
	}

	p.Start.Sample = index
}

// Starting reports whether the first whole frame of the stream is still to come.
//
// Returns:
//   - bool: whether it is.
func (p *Position) Starting() bool {
	return p.Last.BlockSize == 0 && p.Next == p.Start.Sample
}

// origin returns where the stream starts by its metadata.
//
// Parameters:
//   - first: the lowest index that a frame gives. A seek table that names a later start is wrong.
//
// Returns:
//   - int64: the index of the first sample, or [Unknown] without STREAMINFO.
func (p *Position) origin(first int64) int64 {
	if p.Start.Sample < p.Splice && p.Splice <= first {
		return p.Splice
	}

	return p.Start.Sample
}

// lostStart returns how many samples damage has destroyed before the first whole frame.
//
// A stream that is joined midway lacks samples there too, but its bytes do not account for them.
//
// Parameters:
//   - header: the header of the first whole frame.
//   - audio: the number of bytes between the metadata and that frame. It is not above 0 when the frame lies in the
//     metadata, or when nothing shows where that ends.
//   - size: the size of a missing frame in bytes, as far as the first whole one shows it.
//
// Returns:
//   - int64: all of the missing samples, or 0 when the stream was joined midway.
func (p *Position) lostStart(header frame.Header, audio, size int64) int64 {
	first := p.Step.First(header)
	lowest := first

	if p.opening.seen() {
		damaged := header

		damaged.Number = min(header.Number, p.opening.number)
		lowest = p.Step.First(damaged)
	}

	start := p.origin(lowest)
	missing := max(first-start, 0)

	// The stream has the damaged frame with the lowest number, so only bytes before that one show earlier frames.
	if lowest < first && !p.held(header, lowest-start, p.opening.audio, size) {
		return 0
	}

	earlier, _ := p.opening.upTo(header.Number)
	if !p.held(header, missing-earlier.shown(p.Step, header), audio, size) {
		return 0
	}

	return missing
}

// held reports whether the bytes at the start of the audio have held a number of samples.
//
// A stream can be joined inside a frame. The rest of it can be as large as the largest frame, but it shows only one.
//
// Parameters:
//   - header: the header of the first whole frame.
//   - samples: the number of samples.
//   - audio: the number of bytes.
//   - size: the size of the first whole frame in bytes.
//
// Returns:
//   - bool: whether they have. It is true when there are no samples to hold.
func (p *Position) held(header frame.Header, samples, audio, size int64) bool {
	if samples <= 0 {
		return true
	}

	longest := int64(cmp.Or(p.Largest, header.BlockSize))
	if p.Step.CountsFrames(header) {
		longest = p.Step.Unit(header)
	}

	largest := cmp.Or(p.LargestFrame, longest*int64(header.Channels*header.BitDepth)/bitsPerByte)

	// Blocks can differ in size, so what counts is how many bytes a sample takes.
	quiet := float64(largest) / float64(quietShare*longest)
	needed := float64(samples-longest) * max(float64(size)/float64(header.BlockSize), quiet)

	return audio > 0 && needed <= float64(spread*max(audio-largest, 0))
}
