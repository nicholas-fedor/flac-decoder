// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import "math"

// Work counts what the searches in a file cost, so that they can stop before a crafted file makes them go over the same
// bytes hundreds of times.
type Work struct {
	// Done is how much there has been so far. These count as one:
	//   - Each byte that the decoder has used.
	//   - Each other byte of an Ogg file that the reader has gone over, such as the pages of a video.
	//   - Each byte of a frame that has failed. The search then goes on right after its first one.
	//   - Every eight samples that a frame holds by its header.
	Done int64
	// allowed is how much there can be before [Work.Spent] reports that the limit has come.
	allowed int64
}

// Limits of the work on a file.
const (
	// maxWalks is how many times searches can go over the file. Each one can go over a long gap again.
	maxWalks = 4
	// extraWork is how much work they can do on top of that. In a short file, many of them meet the same frames.
	extraWork = 16 << 20
	// maxSize is the largest size that counts. The limit would overflow with the highest number that a file can say.
	maxSize = math.MaxInt64 / 2 / maxWalks
	// samplesPerByte is how many samples take as much work as a byte.
	samplesPerByte = 8
)

// AllowWork lets searches go over the file again and again, up to a limit. What they have done before does not count.
//
// The limit goes by the size of the file, however short the audio is. One search can go over all of it. The last byte
// of the audio can start a frame header before a long video, for example.
func (s *Source) AllowWork() {
	s.Work.allowed = s.Work.Done + maxWalks*min(s.input.size, maxSize) + extraWork
}

// AddBytes counts the bytes of a frame that has failed.
//
// Parameters:
//   - count: the number of bytes that were read for it.
func (w *Work) AddBytes(count int) {
	w.Done += int64(count)
}

// AddSamples counts the samples of a frame that is about to be decoded. A few bytes can hold many.
//
// Parameters:
//   - count: the number of samples by its header, counting every channel.
func (w *Work) AddSamples(count int) {
	w.Done += int64(count) / samplesPerByte
}

// Spent reports whether searches have come to the limit that they were given.
//
// Returns:
//   - bool: whether they have.
func (w *Work) Spent() bool {
	return w.Done >= w.allowed
}
