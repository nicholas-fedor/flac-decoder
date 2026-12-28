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
	// Next is the index of the first sample after the frame before.
	Next int64
	// silent is the number of samples from there to the end of the last damaged frame after it.
	silent int64
	// seen is how many samples the damaged frames up to there have, as far as their headers have shown them.
	seen int64
	// apart is the same for the damaged frames that give no silence unless a whole frame follows.
	apart int64
	// opening is one of the damaged frames before the first whole one.
	opening opening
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

// The longest silence for frames that are missing without a trace. A longer gap can come from a header that is damaged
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
	var none frame.Header

	silence := p.silent

	p.stand(none, p.Next+silence)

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
	p.Found, p.proven = p.Step, p.Settled
}

// Miss notes a damaged frame, which gives silence even when no whole frame follows.
//
// Before the first whole frame of the stream, it only notes what the header shows. It ignores a header in the metadata,
// which is there by chance.
//
// After the first whole frame, it ignores a frame that starts before the next sample. One with too many samples before
// it that no header has shown gives silence only when a whole frame follows. So does one after the end that STREAMINFO
// confirms.
//
// Parameters:
//   - header: the frame's header.
//   - stream: the offset of the frame in the FLAC stream itself. It matters only before the first whole frame.
func (p *Position) Miss(header frame.Header, stream int64) {
	// The size of a block can be as wrong as a number, so a frame counts for no more samples than a block of the stream
	// can have.
	size := int64(min(header.BlockSize, max(p.Last.BlockSize, cmp.Or(p.Largest, header.BlockSize))))

	// Nothing shows what the number counts yet.
	if p.Starting() {
		if stream >= 0 {
			p.apart += size
			p.opening.note(header, stream)
		}

		return
	}

	first := p.Step.First(header)
	if first < p.Next {
		return
	}

	silent, seen := p.Step.After(header)-p.Next, p.seen

	// A frame that starts before the end of the one noted last corrects it.
	if first >= p.Next+p.silent {
		seen += size
	}

	if p.Confirmed(p.Next) || silent > seen+p.maxSilence(header) {
		p.apart += size

		return
	}

	p.silent, p.seen = silent, seen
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

	p.stand(none, sample)

	p.Broken = false

	if p.Final() {
		p.Step, p.Settled = p.Found, p.proven
	}
}

// Pass moves past a frame whose index is above that of the frame before it.
//
// The gap before it gives silence for all of its samples when the bytes there can have held them. Otherwise it gives
// silence for the damaged frames whose headers were seen, and for as many others as can be missing without a trace.
//
// Before the first whole frame of the stream, the gap gives silence for all of its samples or none. A stream that is
// joined midway starts with a higher index too, and nothing is missing there.
//
// Parameters:
//   - header: the frame's header.
//   - lost: the number of bytes between the two. For the first whole frame, it is the offset in the FLAC stream itself.
//   - size: the size of a missing frame in bytes, as far as the frames around the gap show it.
//
// Returns:
//   - int64: the number of silent samples in the place of those that the stream lacks before the frame.
func (p *Position) Pass(header frame.Header, lost, size int64) int64 {
	if !p.Settled {
		p.Settle(header)
	}

	missing := max(p.Step.First(header)-p.Next, 0)
	longest := p.maxSilence(header)

	switch {
	case p.Starting():
		missing = p.lostStart(header, lost, size)
		longest = missing
	case p.Last.BlockSize > 0:
		// Frames with numbers in a row lack nothing between them, whatever their block sizes.
		if header.Number == p.Last.Number+1 {
			missing = 0
		}

		if p.Step.Accounts(p.Last, missing, lost, size) {
			longest = missing
		} else {
			longest += p.seen + p.apart

			p.Broken = true
		}
	default:
	}

	p.stand(header, p.Step.After(header))

	return min(missing, longest)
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
	p.Step = step

	p.stand(header, p.Step.After(header))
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

// maxSilence returns the longest silence for frames that are missing without a trace. It is never shorter than a block.
//
// Parameters:
//   - header: the header of the frame after the gap.
//
// Returns:
//   - int64: the number of samples.
func (p *Position) maxSilence(header frame.Header) int64 {
	size := cmp.Or(p.Last.BlockSize, header.BlockSize)

	longest := maxSilentBlocks * size
	if header.SampleRate > 0 {
		longest = min(longest, maxSilentSeconds*header.SampleRate)
	}

	return int64(max(longest, size))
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

// stand sets the frame before and the index after it. No damaged frame has come since then.
//
// Parameters:
//   - last: the frame's header, or the zero Header when nothing is known of it.
//   - next: the index.
func (p *Position) stand(last frame.Header, next int64) {
	p.Last, p.Next = last, next
	p.silent, p.seen, p.apart = 0, 0, 0
	p.opening = opening{number: 0, audio: 0, seen: false}
}
