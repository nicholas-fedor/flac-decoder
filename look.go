// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"math"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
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

// Limits of the first look for the end of a stream.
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
	// pageWalk is the number of bytes at the end of a search in an Ogg file in which every frame is checked. A move
	// there reads the 64 KiB before the place to find a page, so many short steps would cost more.
	pageWalk = 256 << 10
	// maxStarts is the most places where another stream starts that the search goes back from. It then goes through
	// every header before the last of them, since a crafted file could have thousands.
	maxStarts = 4
)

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
func (d *Decoder) climb(ctx context.Context, low timeline.Frame, within span) (timeline.Frame, bool, error) {
	var falls bool

	for next := low.Offset + 1; next < within.high; {
		at := d.further(low, next, within)

		found, stops, err := d.follow(ctx, low, at, within.high)
		if err != nil {
			return low, false, err
		}

		if found.Offset == timeline.Unknown {
			within.high, falls = at, falls || stops

			continue
		}

		// The search of the jump moves the decoder.
		after := d.walk.Past().Offset

		if at > next && d.hasty(low, found, within) {
			jump := span{first: within.first, last: within.last, high: at, density: found.Density(low.Place)}

			low, stops, err = d.climb(ctx, low, jump)
			if err != nil || stops || d.falls(low, found) {
				return low, true, err
			}
		}

		low, next = found, after
	}

	return low, falls, nil
}

// cross moves on to the frame after a place where the numbers go down, and tells whether that frame starts another
// stream.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - first: the first frame of the stream.
//   - low: the last frame before that place.
//
// Returns:
//   - timeline.Place: where that last frame ends, and the index of the first sample after it.
//   - bool: whether another stream starts for certain.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) cross(ctx context.Context, first, low timeline.Frame) (timeline.Place, bool, error) {
	d.walk.MoveTo(low.Place)

	err := d.walk.Next(ctx, source.NoLimit)
	end := d.walk.Past()

	if err != nil {
		return end, false, err
	}

	err = d.walk.Next(ctx, source.NoLimit)

	// The decoder stays before a frame whose number goes back. It takes one whose number goes up.
	if err != nil || d.walk.Block.HasFrame() {
		return end, false, err
	}

	end.Sample = d.walk.Position.Next

	err = d.walk.Next(ctx, source.NoLimit)

	if err != nil || d.walk.End() != nil {
		return end, d.walk.End() != nil, err
	}

	starts, err := d.starts(ctx, first, low, end.Sample)

	return end, starts, err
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
func (d *Decoder) further(low timeline.Frame, next int64, within span) int64 {
	if within.high <= within.last {
		walk := int64(walkSize)
		if d.walk.Source.Paged() {
			walk = pageWalk
		}

		if within.high-next <= walk {
			return next
		}

		return next + (within.high-next)/2
	}

	near, samples := low.Offset-within.first.Offset, low.Sample-within.first.Sample
	if !d.walk.Position.Complete() {
		near, samples = min(near, within.last-low.Offset), min(samples, d.walk.Position.Limit.Sample-low.Sample)
	}

	if near <= walkSize || d.brief(samples, low.Header.BlockSize) {
		return next
	}

	return max(next, min(low.Offset+near/stride, within.last-d.walk.Largest()))
}

// most returns how many bytes the frames of a stretch of the audio take at the size of the largest one so far.
//
// Parameters:
//   - samples: the number of samples in the stretch.
//   - size: the number of samples in a frame.
//
// Returns:
//   - int64: the number of bytes.
func (d *Decoder) most(samples int64, size int) int64 {
	return samples / int64(size) * d.walk.Largest()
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
func (d *Decoder) brief(samples int64, size int) bool {
	return d.walk.Source.Paged() && samples > 0 && d.most(samples, size) <= walkSize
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
func (d *Decoder) hasty(low, found timeline.Frame, within span) bool {
	left := d.walk.Position.Limit.Sample - found.Sample
	if !d.walk.Source.Paged() || d.walk.Position.Complete() || left <= 0 {
		return false
	}

	jump := found.Sample - low.Sample
	if jump >= min(low.Sample-within.first.Sample, left) {
		return true
	}

	// Frames of the largest size so far can fill the jump, so it need not hold any others. One more frame makes up
	// for the headers of the pages.
	if found.Offset-low.Offset <= d.most(jump, low.Header.BlockSize)+d.walk.Largest() {
		return false
	}

	density := found.Density(low.Place)
	if even*math.Abs(density-within.density) <= within.density {
		return false
	}

	return sparse*density < max(low.Density(within.first), d.walk.Position.Limit.Density(found.Place))
}

// look looks at a few frames for the end of the stream.
//
// It moves the limit back to each place where another stream starts for certain. It also drops the length in STREAMINFO
// when the pages of an Ogg file show that it is too low.
//
// Parameters:
//   - ctx: cancels the search for the frames.
//   - first: the first frame of the stream.
//   - last: where the last frame of the file starts.
//
// Returns:
//   - timeline.Place: the end of the frame before the last place where the numbers go down.
//   - bool: whether the limit is the end of the stream. Otherwise only a look at every header can tell.
//   - error: a read or seek error, or the context's error.
func (d *Decoder) look(ctx context.Context, first timeline.Frame, last int64) (timeline.Place, bool, error) {
	var end timeline.Place

	// Each move to a frame forgets the waste of the failed frames before it, so the look needs a limit of its own.
	d.walk.Source.AllowWork()

	for range maxStarts {
		low, _, err := d.climb(ctx, first, span{first: first.Place, last: last, high: last + 1, density: 0})
		if errors.Is(err, errSpent) {
			return end, false, nil
		}

		if err != nil {
			return end, false, err
		}

		// The search can miss the last frame, since it passes over bytes after many damaged frames.
		if low.Offset == last {
			certain, failure := d.concludes(first, last)

			return end, certain, failure
		}

		var starts bool

		end, starts, err = d.cross(ctx, first, low)
		if err != nil || !starts {
			return end, false, err
		}

		d.walk.Position.Limit, last = end, low.Offset

		// No repeat comes before an end that the length in STREAMINFO confirms.
		if d.walk.Position.Complete() {
			return end, true, nil
		}
	}

	return end, false, nil
}

// concludes reports whether the limit is the end of the stream, when the numbers go up to the last frame before it.
//
// It is, unless the numbers also go past the length in STREAMINFO. Those frames are then none of the stream's, or that
// length is wrong. It is wrong when all pages of an Ogg file up to the last frame belong to one stream, and this then
// drops it. The search has jumped over most of the pages, so this reads them first.
//
// Parameters:
//   - first: the first frame of the stream.
//   - last: where the last frame before the limit starts.
//
// Returns:
//   - bool: whether it is. Otherwise only a look at every header can tell.
//   - error: a read or seek error.
func (d *Decoder) concludes(first timeline.Frame, last int64) (bool, error) {
	if d.walk.Position.Total == 0 || d.walk.Position.Limit.Sample <= d.walk.Position.Total {
		return true, nil
	}

	joined, err := d.walk.Source.ProveJoined(first.Place, last)
	if err != nil || !joined {
		return false, err
	}

	d.walk.Position.Total = 0

	return true, nil
}
