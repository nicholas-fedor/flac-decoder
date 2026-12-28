// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"cmp"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// opening is the damaged frame with the lowest number before the first whole frame of the stream.
type opening struct {
	// number is the coded number of the frame.
	number int64
	// audio is the number of bytes between the metadata and the frame.
	audio int64
	// seen reports whether there is such a frame.
	seen bool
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

// note notes a damaged frame. The one with the lowest number stays.
//
// Parameters:
//   - header: the frame's header.
//   - audio: the number of bytes between the metadata and the frame.
func (o *opening) note(header frame.Header, audio int64) {
	if !o.seen || header.Number < o.number {
		o.number, o.audio, o.seen = header.Number, audio, true
	}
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

	if p.opening.seen {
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

	if !p.held(header, missing-p.apart, audio, size) {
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
