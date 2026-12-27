// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"cmp"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Position is where in the stream the decoder stands, as the coded numbers of the frames give it.
type Position struct {
	// Scope is the part of the file that searches keep to. No move changes it.
	Scope

	// Last is the header of the frame before, or the zero Header after a move and where the stream ends.
	Last frame.Header
	// lost is the header of the last damaged frame after that one, or the zero Header.
	lost frame.Header
	// Next is the index of the first sample after the frame before.
	Next int64
	// Step is what the numbers count, as far as the frames up to here show.
	Step Numbering
	// Settled reports whether frames in a row have shown it.
	Settled bool
	// Broken reports whether the numbers since the last move have gone back, or further ahead than the bytes between
	// two frames account for.
	Broken bool
	// Followed reports whether they have started again where another stream can start, as where one file follows
	// another. No move clears it.
	Followed bool
}

// The longest silence in the place of a gap. A longer gap can come from a header that is damaged
// although its CRC-8 matches.
const (
	// maxSilentSeconds is the most seconds.
	maxSilentSeconds = 5
	// maxSilentBlocks is the most blocks.
	maxSilentBlocks = 50
)

// Finish moves past the damaged frames that no whole frame of the stream follows.
//
// Returns:
//   - int64: the number of silent samples in their place.
func (p *Position) Finish() int64 {
	var (
		none    frame.Header
		silence int64
	)

	if p.lost.BlockSize > 0 {
		silence = min(p.Step.After(p.lost)-p.Next, p.maxSilence(p.lost))

		p.Next = p.Step.After(p.lost)
	}

	p.Last = none

	return silence
}

// Guess sets the step from what the first frame and STREAMINFO say, until frames in a row show it.
//
// A minimum block size below the maximum marks an old stream whose numbers count samples although
// its headers do not say so.
//
// Parameters:
//   - header: the header of the first frame.
//   - info: STREAMINFO, or the zero StreamInfo.
func (p *Position) Guess(header frame.Header, info metadata.StreamInfo) {
	switch {
	case info.MinBlockSize < info.MaxBlockSize:
		p.Step = 1
	case header.Number == 0:
		p.Step = Numbering(header.BlockSize)
	default:
		// The frame can be the last one, which is shorter than the others.
		p.Step = Numbering(max(header.BlockSize, info.MinBlockSize))
	}
}

// Keep makes every later move go back to what the numbers count now, with whether frames in a row have shown it.
func (p *Position) Keep() {
	p.Found, p.Proven = p.Step, p.Settled
}

// Miss notes a damaged frame. It ignores one that starts before the next sample or further ahead than
// silence can reach. It also ignores one after the end that STREAMINFO confirms, which is none of the stream's.
//
// Parameters:
//   - header: the frame's header.
func (p *Position) Miss(header frame.Header) {
	if p.Confirmed(p.Next) {
		return
	}

	missing := header.FirstSample(int(p.Step)) - p.Next

	// Before the first whole frame, nothing shows what the number counts.
	if p.Step > 0 && missing >= 0 && missing <= p.maxSilence(header) {
		p.lost = header
	}
}

// MoveTo stands before a frame that need not follow the one before.
//
// The step is again the one that [Position.Keep] has kept, so that a place has the same index however the decoder came
// there.
//
// Parameters:
//   - sample: the index of the first sample there, or [Unknown].
func (p *Position) MoveTo(sample int64) {
	var none frame.Header

	p.Last, p.lost, p.Next = none, none, sample
	p.Broken = false

	if p.Final() {
		p.Step, p.Settled = p.Found, p.Proven
	}
}

// Pass moves past a frame whose index is above that of the frame before it.
//
// Parameters:
//   - header: the frame's header.
//   - lost: the number of bytes between the two.
//   - size: the size of the frame before in bytes.
//
// Returns:
//   - int64: the number of silent samples in the place of those that the stream lacks before the frame.
func (p *Position) Pass(header frame.Header, lost, size int64) int64 {
	var none frame.Header

	if !p.Settled {
		p.Settle(header)
	}

	missing := max(header.FirstSample(int(p.Step))-p.Next, 0)

	if p.Last.BlockSize > 0 {
		// Frames with numbers in a row lack nothing between them, whatever their block sizes.
		if header.Number == p.Last.Number+1 {
			missing = 0
		}

		p.Broken = p.Broken || !p.Step.Accounts(p.Last, missing, lost, size)
	}

	silence := min(missing, p.maxSilence(header))

	p.Last, p.lost, p.Next = header, none, p.Step.After(header)

	return silence
}

// Settle finds out what the coded numbers count from the frame before and the one after it.
//
// Numbers that count samples are at least a block apart. Numbers exactly a block apart can also count
// frames, when the frames between the two are missing. They settle the step only when STREAMINFO or the
// numbers before them say the same.
//
// Parameters:
//   - header: the header of the frame after.
//
// Returns:
//   - bool: whether the two can be in a row. Otherwise a frame is missing between them, and they show nothing.
func (p *Position) Settle(header frame.Header) bool {
	size := int64(p.Last.BlockSize)
	ahead := header.Number - p.Last.Number

	if header.Variable || ahead <= 0 || ahead > size {
		return ahead <= size
	}

	if ahead == size {
		p.Settled = p.Step == 1
		p.Step = 1
	} else {
		p.Settled = true
		p.Step = Numbering(p.Last.BlockSize)
	}

	p.Next = p.Step.After(p.Last)

	return true
}

// StandAfter stands after a frame.
//
// Parameters:
//   - header: the frame's header.
//   - step: what its number counts.
func (p *Position) StandAfter(header frame.Header, step Numbering) {
	var none frame.Header

	p.Step = step
	p.Last, p.lost, p.Next = header, none, p.Step.After(header)
}

// StepBack stands before a frame whose index is not above that of the frame before it, once the frames up to there have
// ended. The next frame is then the first one of another stream, or one that the stream repeats, or a foreign one.
//
// Parameters:
//   - header: the frame's header.
//   - end: the offset in the file after the frame before it.
//
// Returns:
//   - int64: the number of silent samples in the place of damaged frames at the end.
func (p *Position) StepBack(header frame.Header, end int64) int64 {
	silence := p.Finish()

	// The index of the frame does not show that it comes after the limit, since it starts again in another stream.
	if p.misses(header) || end >= p.Limit.Offset {
		p.restart(header)
	} else {
		p.goBack()
	}

	return silence
}

// goBack stands before a frame that the stream repeats or before a foreign one.
//
// The coded numbers go on counting what they did, since foreign frames can have blocks of another size.
func (p *Position) goBack() {
	p.Settled, p.Broken = true, true
}

// maxSilence returns the longest silence in the place of a gap.
//
// Parameters:
//   - header: the header of the frame after the gap.
//
// Returns:
//   - int64: the number of samples.
func (p *Position) maxSilence(header frame.Header) int64 {
	longest := maxSilentBlocks * cmp.Or(p.Last.BlockSize, header.BlockSize)
	if header.SampleRate > 0 {
		longest = min(longest, maxSilentSeconds*header.SampleRate)
	}

	return int64(longest)
}

// restart stands before a frame that can start another stream. What the coded numbers count is open again.
//
// Parameters:
//   - header: the header of a frame whose index is not above that of the frame before it.
func (p *Position) restart(header frame.Header) {
	p.Settled, p.Broken, p.Followed = false, true, true

	// Any other number can also come from a frame that the stream repeats.
	if header.Number == 0 {
		p.Step = Numbering(header.BlockSize)
	}
}
