// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import "github.com/nicholas-fedor/flac-decoder/frame"

// numbering is what the coded numbers of a stream count, as the number of samples that one step of a number stands for.
// It is 1 when they count samples, and 0 while nothing has shown it.
type numbering int

// scope is the part of a file that the decoder searches, with what is known of the audio there. It is the whole stream,
// but for a search inside some of its frames.
type scope struct {
	// start is the place where the search for the first frame starts, and the index of the first sample there.
	start place
	// limit is the end of the stream that the file starts with, or the zero place for a stream that cannot seek.
	limit place
	// total is the length in STREAMINFO. It is 0 when that is unknown, or when the frames have shown that the stream
	// does not end there.
	total int64
	// found is the numbering that every move goes back to. It is 0 until Open has found the length of the stream,
	// except in a search inside some of the frames.
	found numbering
	// proven reports whether frames in a row have shown that numbering.
	proven bool
	// surveyed reports whether the headers of all frames have shown the end of the stream, when STREAMINFO has no right
	// length. No other stream starts before that end then.
	surveyed bool
}

// after returns the index of the first sample after a frame.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index.
func (n numbering) after(header frame.Header) int64 {
	return header.FirstSample(int(n)) + int64(header.BlockSize)
}

// bound returns the index up to which the samples of a frame are its own. Where the numbers count frames, a block that
// is longer than the step runs into the samples of the next number.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the index, or 0 for the zero Header.
func (n numbering) bound(header frame.Header) int64 {
	return header.FirstSample(int(n)) + min(int64(header.BlockSize), n.unit(header))
}

// countsFrames reports whether the number of a frame counts frames. Otherwise it counts samples.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it does.
func (n numbering) countsFrames(header frame.Header) bool {
	return n > 1 && !header.Variable
}

// restarts reports whether the index of a frame is not above that of the frame before it.
//
// Parameters:
//   - before: the header of the frame before, or the zero Header when there is none.
//   - header: the frame's header.
//
// Returns:
//   - bool: whether it is not.
func (n numbering) restarts(before, header frame.Header) bool {
	switch {
	case before.BlockSize == 0:
		return false
	case header.Variable == before.Variable:
		// Both numbers count the same, whatever that is. The first frames have yet to show it.
		return header.Number <= before.Number
	default:
		return header.FirstSample(int(n)) <= before.FirstSample(int(n))
	}
}

// unit returns how far the index goes up from a frame to the next one.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - int64: the number of samples.
func (n numbering) unit(header frame.Header) int64 {
	if n.countsFrames(header) {
		return int64(n)
	}

	return int64(header.BlockSize)
}

// complete reports whether the limit is at the length in STREAMINFO.
//
// Returns:
//   - bool: whether it is.
func (s *scope) complete() bool {
	return s.confirmed(s.limit.sample)
}

// confirmed reports whether the length in STREAMINFO ends at a sample.
//
// A length of 0 is an unknown one.
//
// Parameters:
//   - end: the index of the first sample after the end.
//
// Returns:
//   - bool: whether it does.
func (s *scope) confirmed(end int64) bool {
	return end > 0 && end == s.total
}

// final reports whether the limit is known to be the end. Until then, Open still looks for it.
//
// Returns:
//   - bool: whether it is.
func (s *scope) final() bool {
	return s.found > 0
}

// misses reports whether a frame before the limit can start another stream that Open has not found.
//
// Open can miss one, unless the length in STREAMINFO ends at the limit or the headers of all frames have shown the end.
// The number 0 still shows it, but proves nothing while Open looks for the limit.
//
// Parameters:
//   - header: the frame's header. Its number is not above that of the frame before it.
//
// Returns:
//   - bool: whether it can.
func (s *scope) misses(header frame.Header) bool {
	return header.Number == 0 && s.final() && !s.surveyed && !s.complete()
}

// needs reports whether the stream can only reach the length in STREAMINFO with a frame at a sample.
//
// Silence stands for the frames that are missing between the start of the audio and the first one.
//
// Parameters:
//   - first: the first frame of the stream.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether it does. It is false when that length is unknown.
func (s *scope) needs(first place, sample int64) bool {
	silent := s.start.sample <= sample && sample < first.sample

	return sample < s.total && !silent
}

// whole returns all of the scope as one part of the file.
//
// Returns:
//   - part: the part.
func (s *scope) whole() part {
	return part{low: s.start, high: s.limit, before: s.start}
}
