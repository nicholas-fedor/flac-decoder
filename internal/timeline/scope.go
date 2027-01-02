// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Scope is the part of a file that the decoder searches, with what is known of the audio there. It is the whole stream,
// but for a search inside some of its frames.
type Scope struct {
	// Start is the place where the search for the first frame starts, and the index of the first sample there.
	Start Place
	// Splice is the index of the first sample by the seek table, or 0. A server names it when it sends a stream from
	// the middle.
	Splice int64
	// Lost is the index of the first sample that the stream has lost before its first frame. When it has lost none, it
	// is the index of that frame.
	Lost int64
	// Limit is the end of the stream that the file starts with, or the zero place for a stream that cannot seek.
	Limit Place
	// Total is the length in STREAMINFO. It is 0 when that is unknown, or when the frames have shown that the stream
	// does not end there.
	Total int64
	// Largest is the maximum block size in STREAMINFO, or 0 when that is unknown.
	Largest int
	// LargestFrame is the maximum frame size in STREAMINFO in bytes, or 0 when that is unknown.
	LargestFrame int64
	// Found is the numbering that every move goes back to. It is 0 until the end of the stream is known, except in
	// a search inside some of the frames.
	Found Numbering
	// proven reports whether frames in a row have shown that numbering.
	proven bool
	// Surveyed reports whether the headers of all frames have shown the limit to be the end, when STREAMINFO has no
	// right length. No other stream starts before it then.
	Surveyed bool
}

// Complete reports whether the limit is at the length in STREAMINFO.
//
// Returns:
//   - bool: whether it is.
func (s *Scope) Complete() bool {
	return s.Confirmed(s.Limit.Sample)
}

// Confirmed reports whether the length in STREAMINFO ends at a sample.
//
// A length of 0 is an unknown one.
//
// Parameters:
//   - end: the index of the first sample after the end.
//
// Returns:
//   - bool: whether it does.
func (s *Scope) Confirmed(end int64) bool {
	return end > 0 && end == s.Total
}

// Describe sets what STREAMINFO says of the length and of the largest block and frame.
//
// Parameters:
//   - info: STREAMINFO, or the zero StreamInfo.
func (s *Scope) Describe(info metadata.StreamInfo) {
	s.Total, s.Largest, s.LargestFrame = info.Samples, info.MaxBlockSize, int64(info.MaxFrameSize)
}

// Final reports whether the limit is known to be the end. Until then, the search for it goes on.
//
// Returns:
//   - bool: whether it is.
func (s *Scope) Final() bool {
	return s.Found > 0
}

// Needs reports whether the stream can only reach the length in STREAMINFO with a frame at a sample.
//
// It cannot get back the frames that it has lost before its first one.
//
// Parameters:
//   - first: the first frame of the stream.
//   - sample: the index of the sample.
//
// Returns:
//   - bool: whether it does. It is false when that length is unknown.
func (s *Scope) Needs(first Place, sample int64) bool {
	lost := s.Lost <= sample && sample < first.Sample

	return sample < s.Total && !lost
}

// PartOf returns the part of the file to search for a sample.
//
// Parameters:
//   - parts: the parts of the scope, in the order in which they come first for a sample. There can be none.
//   - sample: the index of the sample.
//
// Returns:
//   - Part: the first part that can hold the sample. When there is none, it is the one with the next higher index, or
//     the whole scope for an index below that of the start of the audio.
func (s *Scope) PartOf(parts []Part, sample int64) Part {
	chosen, next := s.Whole(), int64(Unknown)

	for _, each := range parts {
		// The end of the stream belongs to the part before it.
		if each.Low.Sample <= sample && (sample < each.High.Sample || each.High == s.Limit) {
			return each
		}

		if s.Start.Sample <= sample && sample < each.Low.Sample && each.Low.Sample < next {
			chosen, next = each, each.Low.Sample
		}
	}

	return chosen
}

// Whole returns all of the scope as one part of the file.
//
// Returns:
//   - Part: the part.
func (s *Scope) Whole() Part {
	return Part{Low: s.Start, High: s.Limit, Before: s.Start}
}

// Within returns the scope of a search inside some of the frames. What is known of the length of the stream stays.
//
// Parameters:
//   - start: the start of the first of those frames.
//   - limit: a place after the last one.
//   - step: what their numbers count.
//
// Returns:
//   - Scope: the scope.
func (s *Scope) Within(start, limit Place, step Numbering) Scope {
	return Scope{
		Start: start, Splice: 0, Lost: start.Sample, Limit: limit, Total: s.Total, Largest: s.Largest,
		LargestFrame: s.LargestFrame, Found: step, proven: true, Surveyed: s.Surveyed,
	}
}

// misses reports whether a frame before the limit can start another stream, so that the limit is not the end.
//
// None can when the length in STREAMINFO ends at the limit, or when the headers of all frames have shown the end.
// Otherwise the number 0 shows one, but it proves nothing until the limit is final.
//
// Parameters:
//   - header: the frame's header. Its number is not above that of the frame before it.
//
// Returns:
//   - bool: whether it can.
func (s *Scope) misses(header frame.Header) bool {
	return header.Number == 0 && s.Final() && !s.Surveyed && !s.Complete()
}
