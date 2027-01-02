// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import "github.com/nicholas-fedor/flac-decoder/frame"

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

// frameBound returns the size that the largest frame of the stream counts with.
//
// Parameters:
//   - header: the header of the first whole frame.
//   - unseen: the number of samples before that frame that nothing shows, or [Unknown].
//
// Returns:
//   - int64: the size in bytes.
func (p *Position) frameBound(header frame.Header, unseen int64) int64 {
	longest := p.longest(header)

	// The missing blocks can be longer than the first whole one.
	missing := header

	missing.BlockSize = int(longest)

	if p.LargestFrame > 0 && unseen <= p.maxSilence(missing) {
		return p.LargestFrame
	}

	// The size in STREAMINFO can be unknown or too low. One that is too low lets the rest of one frame account for a
	// long gap, so the largest frame is at least an uncompressed one there.
	return max(p.LargestFrame, longest*int64(header.Channels*header.BitDepth)/bitsPerByte)
}

// longest returns how many samples the longest block of the stream can have.
//
// Parameters:
//   - header: the header of the first whole frame.
//
// Returns:
//   - int64: the number of samples. Where the numbers count frames, all blocks but the last have the same size,
//     whatever STREAMINFO says.
func (p *Position) longest(header frame.Header) int64 {
	if p.Step.CountsFrames(header) {
		return p.Step.Unit(header)
	}

	return int64(max(p.Largest, header.BlockSize))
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
	lowest, leading, hidden := first, audio, int64(0)

	earlier, _ := p.seen.upTo(header.Number)
	if earlier.some {
		noted := header

		noted.Number = earlier.first
		lowest, leading = p.Step.First(noted), earlier.audio
		hidden = first - lowest - p.held(header, header.BlockSize, lowest, first)
	}

	start := p.origin(lowest)

	// The bytes from the damaged frame on can show the rest of the gap, whatever the size of the largest frame is.
	if p.carried(header, first-lowest, audio-leading, size, p.frameBound(header, Unknown)) {
		hidden = 0
	}

	// A wrong header can split a long gap into two short ones, so the samples before and after it count together.
	largest := p.frameBound(header, max(lowest-start, 0)+hidden)

	// The stream has the first of the damaged frames in order, so only bytes before that one show earlier frames.
	if !p.carried(header, lowest-start, leading, size, largest) {
		return 0
	}

	// Where the numbers count samples, the first whole block can be far shorter than the longest one.
	longest := max(p.maxSilence(header), p.longest(header))

	// From the damaged frame on, frames can also be missing without a trace. Bytes and headers are not combined, since
	// the frames with whole headers take some of the bytes.
	if hidden > longest && !p.carried(header, first-lowest, audio-leading, size, largest) {
		return 0
	}

	return max(first-start, 0)
}

// carried reports whether some bytes before the first whole frame have held a number of samples.
//
// A stream can be joined inside a frame. The rest of it can be as large as the largest frame, but it shows only one.
//
// Parameters:
//   - header: the header of the first whole frame.
//   - samples: the number of samples.
//   - audio: the number of bytes.
//   - size: the size of the first whole frame in bytes.
//   - largest: the size of the largest frame in bytes.
//
// Returns:
//   - bool: whether they have. It is true when there are no samples to hold.
func (p *Position) carried(header frame.Header, samples, audio, size, largest int64) bool {
	if samples <= 0 {
		return true
	}

	longest := p.longest(header)

	// Blocks can differ in size, so what counts is how many bytes a sample takes.
	quiet := float64(largest) / float64(quietShare*longest)
	needed := float64(samples-longest) * max(float64(size)/float64(header.BlockSize), quiet)

	return audio > 0 && needed <= float64(spread*max(audio-largest, 0))
}
