// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"cmp"
	"math"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// position is where in the stream the decoder stands, as the coded numbers of the frames give it.
type position struct {
	// last is the header of the frame before, or the zero Header after a move and where the stream ends.
	last frame.Header
	// lost is the header of the last damaged frame after that one, or the zero Header.
	lost frame.Header
	// next is the index of the first sample after the frame before.
	next int64
	// step is the number of samples that one step of a coded number stands for. It is 1 when the
	// numbers count samples.
	step int
	// found is the step that every move goes back to. It is 0 until Open has found the length, but for a search inside
	// some of the frames.
	found int
	// settled reports whether frames in a row have shown the step.
	settled bool
	// proven is the value of settled that every move goes back to with it.
	proven bool
	// broken reports whether the numbers since the last move have gone back, or further ahead than the bytes between
	// two frames account for.
	broken bool
	// followed reports whether they have started again where another stream can start, as where one file follows
	// another. No move clears it.
	followed bool
}

// The longest silence in the place of a gap. A longer gap can come from a header that is damaged
// although its CRC-8 matches.
const (
	// maxSilentSeconds is the most seconds.
	maxSilentSeconds = 5
	// maxSilentBlocks is the most blocks.
	maxSilentBlocks = 50
)

// unknown is the index of the next sample when only the next frame can tell it. No sample of a
// stream has it.
const unknown = math.MaxInt64

// accounts reports whether some bytes can have held the frames that are missing. One more frame can be gone without a
// trace.
//
// Parameters:
//   - lost: the number of bytes.
//   - missing: the number of frames.
//   - size: the mean size of a frame in bytes.
//
// Returns:
//   - bool: whether they can. Frames differ in size, so half the bytes are enough.
func accounts(lost, missing, size int64) bool {
	return (missing-1)*size <= half*lost
}

// countsFrames reports whether a coded number counts frames. Otherwise it counts samples.
//
// Parameters:
//   - header: the header with the number.
//   - step: the number of samples that one step of the number stands for.
//
// Returns:
//   - bool: whether it does.
func countsFrames(header frame.Header, step int) bool {
	return step > 1 && !header.Variable
}

// unit returns how far the index goes up from a frame to the next one.
//
// Parameters:
//   - header: the frame's header.
//   - step: the number of samples that one step of its number stands for.
//
// Returns:
//   - int64: the number of samples.
func unit(header frame.Header, step int) int64 {
	if countsFrames(header, step) {
		return int64(step)
	}

	return int64(header.BlockSize)
}

// after returns the index of the first sample after a frame.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index.
func (p *position) after(header frame.Header) int64 {
	return header.FirstSample(p.step) + int64(header.BlockSize)
}

// bound returns the index up to which the samples of a frame are its own. Where the numbers count frames, a block that
// is longer than the step runs into the samples of the next number.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index, or 0 for the zero Header.
func (p *position) bound(header frame.Header) int64 {
	return header.FirstSample(p.step) + min(int64(header.BlockSize), unit(header, p.step))
}

// finish moves past the damaged frames that no whole frame of the stream follows.
//
// Returns:
//   - int64: the number of silent samples in their place.
func (p *position) finish() int64 {
	var (
		none    frame.Header
		silence int64
	)

	if p.lost.BlockSize > 0 {
		silence = min(p.after(p.lost)-p.next, p.maxSilence(p.lost))

		p.next = p.after(p.lost)
	}

	p.last = none

	return silence
}

// goBack stands before a frame that the stream repeats or before a foreign one, once finish has ended those before it.
//
// The coded numbers go on counting what they did, since foreign frames can have blocks of another size.
func (p *position) goBack() {
	p.settled, p.broken = true, true
}

// guess sets the step from what the first frame and STREAMINFO say, until frames in a row show it.
//
// A minimum block size below the maximum marks an old stream whose numbers count samples although
// its headers do not say so.
//
// Parameters:
//   - header: the header of the first frame.
//   - info: STREAMINFO, or the zero StreamInfo.
func (p *position) guess(header frame.Header, info metadata.StreamInfo) {
	switch {
	case info.MinBlockSize < info.MaxBlockSize:
		p.step = 1
	case header.Number == 0:
		p.step = header.BlockSize
	default:
		// The frame can be the last one, which is shorter than the others.
		p.step = max(header.BlockSize, info.MinBlockSize)
	}
}

// maxSilence returns the longest silence in the place of a gap.
//
// Parameters:
//   - header: the header of the frame after the gap.
//
// Returns:
//   - int64: the number of samples.
func (p *position) maxSilence(header frame.Header) int64 {
	longest := maxSilentBlocks * cmp.Or(p.last.BlockSize, header.BlockSize)
	if header.SampleRate > 0 {
		longest = min(longest, maxSilentSeconds*header.SampleRate)
	}

	return int64(longest)
}

// miss notes a damaged frame. It ignores one that starts before the next sample or further ahead than
// silence can reach.
//
// Parameters:
//   - header: the frame's header.
func (p *position) miss(header frame.Header) {
	missing := header.FirstSample(p.step) - p.next

	// Before the first whole frame, nothing shows what the number counts.
	if p.step > 0 && missing >= 0 && missing <= p.maxSilence(header) {
		p.lost = header
	}
}

// moveTo stands before a frame that need not follow the one before.
//
// The step is again the one from the start of the file, so that a place has the same index however the
// decoder came there.
//
// Parameters:
//   - sample: the index of the first sample there, or unknown.
func (p *position) moveTo(sample int64) {
	var none frame.Header

	p.last, p.lost, p.next = none, none, sample
	p.broken = false

	if p.found > 0 {
		p.step, p.settled = p.found, p.proven
	}
}

// pass moves past a frame whose index is above that of the frame before it.
//
// Parameters:
//   - header: the frame's header.
//   - lost: the number of bytes between the two.
//   - size: the size of the frame before in bytes.
//
// Returns:
//   - int64: the number of silent samples in the place of those that the stream lacks before the frame.
func (p *position) pass(header frame.Header, lost, size int64) int64 {
	var none frame.Header

	if !p.settled {
		p.settle(header)
	}

	missing := max(header.FirstSample(p.step)-p.next, 0)

	if p.last.BlockSize > 0 {
		// Frames with numbers in a row lack nothing between them, whatever their block sizes.
		if header.Number == p.last.Number+1 {
			missing = 0
		}

		p.broken = p.broken || !accounts(lost, missing/unit(p.last, p.step), size)
	}

	silence := min(missing, p.maxSilence(header))

	p.last, p.lost, p.next = header, none, p.after(header)

	return silence
}

// restart stands before a frame that can start another stream, once finish has ended the frames before it.
// What the coded numbers count is open again.
//
// Parameters:
//   - header: the header of a frame whose index is not above that of the frame before it.
func (p *position) restart(header frame.Header) {
	p.settled, p.broken, p.followed = false, true, true

	// Any other number can also come from a frame that the stream repeats.
	if header.Number == 0 {
		p.step = header.BlockSize
	}
}

// restarts reports whether the index of a frame is not above that of the frame before it.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it is not.
func (p *position) restarts(header frame.Header) bool {
	switch {
	case p.last.BlockSize == 0:
		return false
	case header.Variable == p.last.Variable:
		// Both numbers count the same, whatever that is. The first frames have yet to show it.
		return header.Number <= p.last.Number
	default:
		return header.FirstSample(p.step) <= p.last.FirstSample(p.step)
	}
}

// settle finds out what the coded numbers count from the frame before and the one after it.
//
// Numbers that count samples are at least a block apart. Numbers exactly a block apart can also count
// frames, when the frames between the two are missing. They settle the step only when STREAMINFO or the
// numbers before them say the same.
//
// Parameters:
//   - header: the header of the frame after.
func (p *position) settle(header frame.Header) {
	size := int64(p.last.BlockSize)
	ahead := header.Number - p.last.Number

	if header.Variable || ahead <= 0 || ahead > size {
		return
	}

	if ahead == size {
		p.settled = p.step == 1
		p.step = 1
	} else {
		p.settled = true
		p.step = p.last.BlockSize
	}

	p.next = p.after(p.last)
}

// standAfter stands after a frame.
//
// Parameters:
//   - header: the frame's header.
//   - step: the number of samples that one step of its number stands for.
func (p *position) standAfter(header frame.Header, step int) {
	var none frame.Header

	p.step = step
	p.last, p.lost, p.next = header, none, p.after(header)
}
