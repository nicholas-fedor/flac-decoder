// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

// work counts what the searches in a file cost, so that they can stop before a crafted file makes them go over the same
// bytes hundreds of times.
type work struct {
	// done is how much there has been so far. These count as one:
	//   - Each byte that the decoder has used.
	//   - Each other byte of an Ogg file that the reader has gone over, such as the pages of a video.
	//   - Each byte of a frame that has failed. The search then goes on right after its first one.
	//   - Every eight samples that a frame holds by its header.
	done int64
	// allowed is how much there can be before the comparisons of frames stop.
	allowed int64
	// size is the size of the file in bytes, as the file gives it. One search can go over all of it, however short the
	// audio is, as when the last byte of the audio starts a frame header and a long video follows.
	size int64
}

// Limits of the work on a file.
const (
	// maxWalks is how many times searches can go over the file. Each one can go over a long gap again.
	maxWalks = 4
	// extraWork is how much work they can do on top of that. In a short file, many of them meet the same frames.
	extraWork = 16 << 20
	// maxSize is the largest size that counts. An [io.SectionReader] over a file of unknown size can give the highest
	// number there is, and the limit would then overflow.
	maxSize = unknown / half / maxWalks
)

// allow lets searches go over the file again and again, up to a limit. What they have done before does not count.
func (w *work) allow() {
	w.allowed = w.done + maxWalks*min(w.size, maxSize) + extraWork
}

// spent reports whether searches have come to the limit that they were given.
//
// Returns:
//   - bool: whether they have.
func (w *work) spent() bool {
	return w.done >= w.allowed
}
