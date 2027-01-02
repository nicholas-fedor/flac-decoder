// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"errors"
	"math"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// span is the bytes in a part of the file in which a search looks for the place where the numbers go down.
type span struct {
	// first is the first frame of the part.
	first timeline.Place
	// last is where the last frame of the part starts.
	last int64
	// high is the offset before which the search ends. It is after the last frame when the search covers the whole
	// part.
	high int64
	// density is how many samples there are for each byte of the jump that the search goes back over. It is 0 when it
	// goes back over none.
	density float64
}

// Limits of a climb.
const (
	// stride divides the distance to the nearer end of a part of the file to give how much further the next
	// frame to check is.
	stride = 4
	// sparse is how many times fewer samples for each byte a jump must have than the file before or after it to be
	// searched.
	sparse = 2
	// even divides the samples for each byte of a jump to give by how much those of a piece of it can differ. Both then
	// have the same mix of audio and video, so few samples for each byte of the piece show nothing new.
	even = 4
	// moves is how many moves the bytes that are left of a search have to outweigh before it jumps over some of them. A
	// move in an Ogg file reads many bytes to find a page, so it costs less to check every frame of fewer bytes.
	moves = 4
	// walkSize is the number of bytes in which every frame is checked, at both ends of a part of the file and where a
	// stream ends.
	walkSize = 32 << 10
)

// errSpent means that the searches have come to the limit of their work.
var errSpent = errors.New("too much work")

// climb finds the last frame before the numbers go down in a part of the file.
//
// It jumps over most frames. When a jump in an Ogg file can have led over that place, it searches the bytes between.
//
// Parameters:
//   - ctx: cancels the search.
//   - low: a frame of the part. The search starts right after it.
//   - within: the bytes to search.
//
// Returns:
//   - timeline.Frame: the frame. It is the last one before the end of the search when the numbers only go up.
//   - bool: whether the numbers go down after it, or the stream ends there.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (e explorer) climb(ctx context.Context, low timeline.Frame, within span) (timeline.Frame, bool, error) {
	var falls bool

	for next := low.Offset + 1; next < within.high; {
		at := e.further(low, next, within)

		found, stops, err := e.follow(ctx, low, at, within.high)
		if err != nil {
			return low, false, err
		}

		if found.Offset == timeline.Unknown {
			within.high, falls = at, falls || stops

			continue
		}

		// The search of the jump moves the walker.
		after := e.walk.Past().Offset

		if at > next && e.hasty(low, found, within) {
			jump := span{first: within.first, last: within.last, high: at, density: found.Density(low.Place)}

			low, stops, err = e.climb(ctx, low, jump)
			if err != nil || stops || e.falls(low, found) {
				return low, true, err
			}
		}

		low, next = found, after
	}

	return low, falls, nil
}

// brief reports whether a stretch of the audio in an Ogg file is so short that the search checks every frame in it.
//
// Silent frames are tiny, so 32 KiB of them can lie beside minutes of a video.
//
// Parameters:
//   - samples: the number of samples in the stretch. It is negative when the numbers have gone past those at its end.
//   - size: the number of samples in a frame.
//
// Returns:
//   - bool: whether its frames take at most 32 KiB. It is false in a native file, where the bytes tell it.
func (e explorer) brief(samples int64, size int) bool {
	return e.walk.Source.Paged() && samples > 0 && e.most(samples, size) <= walkSize
}

// falls reports whether the index or the number of a frame is not above that of a frame before it.
//
// The number can go down where the index does not, as in another stream with longer blocks that lacks its
// first frames.
//
// Parameters:
//   - low: the frame before.
//   - found: the frame.
//
// Returns:
//   - bool: whether one of them is not.
func (e explorer) falls(low, found timeline.Frame) bool {
	return found.Sample <= low.Sample || e.walk.Position.Step.Restarts(low.Header, found.Header)
}

// follow finds the first whole frame between two offsets, unless the numbers go down there.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - low: the frame before it.
//   - from: the first offset in the file.
//   - until: the offset after the last one.
//
// Returns:
//   - timeline.Frame: the frame, or one after every other place when there is none.
//   - bool: whether the numbers go down there, or the stream ends before the last of those offsets.
//   - error: an error when the work has come to its limit, a read or seek error, or the context's error.
func (e explorer) follow(ctx context.Context, low timeline.Frame, from, until int64) (timeline.Frame, bool, error) {
	if e.walk.Source.Work.Spent() {
		return low, false, errSpent
	}

	at, err := e.walk.Probe(ctx, from, until)
	if err != nil || at.Offset == timeline.Unknown {
		stops := e.walk.ChangedFormat() || !e.walk.Source.Exhausted(until)

		return timeline.Frame{Place: at, Header: low.Header}, stops, err
	}

	found, err := e.walk.Recount(ctx)

	falls := e.falls(low, found)
	if falls {
		found.Place = timeline.Nowhere()
	}

	return found, falls, err
}

// further returns where to look for the next frame to check in a part of the file.
//
// It is ahead of the last frame that the search has reached. The step is a quarter of the distance to the nearer end of
// the part. Within 32 KiB of either end, it leads right after that frame. A repeat at the end of the part goes back
// over more frames than come after that place. Without a video, no step therefore passes over it. When the length in
// STREAMINFO ends with the file, there is no such repeat, and the steps grow up to the last frame.
//
// In an Ogg file, a video can take up those 32 KiB. The first and the last 32 KiB of the audio count there too.
//
// When the search ends before the last frame of the part, the offset is in the middle of the bytes that are left. In
// the last 32 KiB of them, it is right after the last frame that the search has reached. In an Ogg file, these are the
// last 256 KiB.
//
// Parameters:
//   - low: the last frame that the search has reached.
//   - next: the offset after that frame.
//   - within: the bytes to search.
//
// Returns:
//   - int64: the offset in the file.
func (e explorer) further(low timeline.Frame, next int64, within span) int64 {
	if within.high <= within.last {
		if within.high-next <= max(walkSize, moves*e.walk.Source.MoveCost()) {
			return next
		}

		return next + (within.high-next)/2
	}

	near, samples := low.Offset-within.first.Offset, low.Sample-within.first.Sample
	if !e.walk.Position.Complete() {
		near, samples = min(near, within.last-low.Offset), min(samples, e.walk.Position.Limit.Sample-low.Sample)
	}

	if near <= walkSize || e.brief(samples, low.Header.BlockSize) {
		return next
	}

	return max(next, min(low.Offset+near/stride, within.last-e.walk.Largest()))
}

// hasty reports whether a jump between two frames of an Ogg file can have led over a place where the numbers go down.
//
// A jump takes at most a quarter of the bytes on either side, so it should take about that much of the audio too. The
// pages of a video can take up most of the bytes on one side instead. The jump is then too long for the audio there.
//
// Parameters:
//   - low: the frame before the jump.
//   - found: the one after it.
//   - within: the bytes that the search covers.
//
// Returns:
//   - bool: whether it can. It is false in a native file, and when the length in STREAMINFO ends with the part. It is
//     also false where the numbers have gone past those at the end of the part. A jump over that place then leads to a
//     lower one.
func (e explorer) hasty(low, found timeline.Frame, within span) bool {
	left := e.walk.Position.Limit.Sample - found.Sample
	if !e.walk.Source.Paged() || e.walk.Position.Complete() || left <= 0 {
		return false
	}

	jump := found.Sample - low.Sample
	if jump >= min(low.Sample-within.first.Sample, left) {
		return true
	}

	// Frames of the largest size so far can fill the jump, so it need not hold any others. One more frame makes up
	// for the headers of the pages.
	if found.Offset-low.Offset <= e.most(jump, low.Header.BlockSize)+e.walk.Largest() {
		return false
	}

	density := found.Density(low.Place)
	if even*math.Abs(density-within.density) <= within.density {
		return false
	}

	return sparse*density < max(low.Density(within.first), e.walk.Position.Limit.Density(found.Place))
}

// most returns how many bytes the frames of a stretch of the audio take at the size of the largest one so far.
//
// Parameters:
//   - samples: the number of samples in the stretch.
//   - size: the number of samples in a frame.
//
// Returns:
//   - int64: the number of bytes.
func (e explorer) most(samples int64, size int) int64 {
	return samples / int64(size) * e.walk.Largest()
}
