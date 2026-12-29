// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Position is where in the stream the decoder stands, as the coded numbers of the frames give it.
type Position struct {
	// seen is what the headers of the damaged frames after the last whole one show.
	seen damaged

	// Scope is the part of the file that searches keep to. No move changes it.
	Scope //nolint:embeddedstructfieldcheck // With the slices first, the garbage collector scans less of the struct.

	// Last is the header of the frame before, or the zero Header after a move and where the stream ends.
	Last frame.Header
	// Next is the index of the first sample after the frame before.
	Next int64
	// silent is the number of samples from there to the end of the last damaged frame after it.
	silent int64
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

// Change stands before a frame of another format. When the frame starts another stream, what the numbers count is open
// again, and the lengths are those of that stream.
//
// Parameters:
//   - header: the frame's header.
//   - info: the STREAMINFO between the two formats, or the zero StreamInfo.
func (p *Position) Change(header frame.Header, info metadata.StreamInfo) {
	var none frame.Header

	p.Revise(header)

	if p.Gap(header) < 0 {
		p.restart(header)
		p.Guess(header, info)
		p.Describe(info)
	}

	p.stand(none, p.Step.First(header))
}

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

// Gap returns how many samples are missing before a frame, by its number. A guess of what the numbers count is first
// revised as in [Position.Revise], for this result alone.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the number of samples, after the damaged frames that give silence. It is below 0 when the number goes
//     back, as it does where another stream starts.
func (p *Position) Gap(header frame.Header) int64 {
	stands := *p
	stands.Revise(header)

	return stands.Step.First(header) - stands.Next - stands.silent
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
	// Nothing shows what the number counts yet.
	if p.Starting() {
		if stream >= 0 {
			p.seen.note(header, p.Largest)
			p.seen.follow(header.Number, stream)
		}

		return
	}

	if p.Step.First(header) < p.Next {
		return
	}

	p.seen.note(header, p.Largest)

	silent := p.Step.After(header) - p.Next
	hidden := silent - p.held(header, 0, p.Next, p.Step.Bound(header))

	if p.Confirmed(p.Next) || hidden > p.maxSilence(header) {
		return
	}

	if p.seen.follow(p.Step.First(header), stream) {
		p.silent = silent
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
			longest += p.held(header, header.BlockSize, p.Next, p.Step.First(header))

			p.Broken = true
		}
	default:
	}

	p.stand(header, p.Step.After(header))

	return min(missing, longest)
}

// Revise corrects a guess of what the numbers count, when the frame before and one next to a change of format have
// numbers in a row that show something else. It settles nothing, since the second one can be a foreign frame.
//
// Parameters:
//   - header: the header of the second frame.
func (p *Position) Revise(header frame.Header) {
	if p.Settled || p.Last.BlockSize == 0 {
		return
	}

	step := p.Step.Revised(p.Last, header)
	if step != p.Step {
		p.Step, p.Next = step, step.After(p.Last)
	}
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
// Where the numbers count frames, a short last block does not make it shorter.
//
// Parameters:
//   - header: the header of the frame after the gap.
//
// Returns:
//   - int64: the number of samples.
func (p *Position) maxSilence(header frame.Header) int64 {
	size := p.Step.Unit(header)
	if p.Last.BlockSize > 0 {
		size = p.Step.Unit(p.Last)
	}

	longest := maxSilentBlocks * size
	if header.SampleRate > 0 {
		longest = min(longest, maxSilentSeconds*int64(header.SampleRate))
	}

	return max(longest, size)
}

// restart stands before a frame that can start another stream. What the coded numbers count is open again.
//
// Parameters:
//   - header: the frame's header.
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
	var none damaged

	p.Last, p.Next = last, next
	p.silent, p.seen = 0, none
}
