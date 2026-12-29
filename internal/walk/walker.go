// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/block"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Walker stands somewhere in a stream, mostly right after a frame that it has decoded.
//
// [Walker.Start] makes a zero Walker ready to use.
type Walker struct {
	// end is how the stream ended, or nil while it goes on.
	end error
	// Source holds the bytes from the next frame onward.
	Source *source.Source
	// opened is the stream that the walker has started with, or nil while it has gone on with no other format.
	opened *state
	// left is the stream before the last change of format, or nil when there was none.
	left *state
	// other is the change of format that has ended the stream, or nil.
	other *change
	// seekTable holds the seek points, or is nil when the stream has none.
	seekTable []metadata.SeekPoint
	// Parts are the parts of the file that hold the stream. Without any, a search covers all of it up to the limit.
	Parts []timeline.Part
	// reader reads the bits of a frame.
	reader bits.Reader
	// Block holds the samples of the frame decoded last that are left, and the silence before them.
	Block block.Block
	// spare is the block that a move decodes into, so that a move that fails can go back to the other.
	spare block.Block
	// Position is where the stream goes on after the block, and the part of the file that searches keep to.
	Position timeline.Position
	// streamInfo describes the stream, or is the zero StreamInfo when the stream does not.
	streamInfo metadata.StreamInfo
	// implied is the STREAMINFO that gives what the headers of the frames leave out. It is that of another stream of
	// the same format once the walker plays that.
	implied metadata.StreamInfo
	// info describes the audio, or is the zero Info before the first frame.
	info Info
	// Stats counts what the walk has met.
	Stats Stats
	// first is the offset of the first whole frame, from which seek points count.
	first int64
	// current is the offset of the frame decoded last, or where the walker moved since.
	current int64
	// size is the number of bytes that the frame at current takes up in the file, or 0 when the walker has not
	// decoded it.
	size int64
	// stream is the same offset as current in the FLAC stream itself, which leaves out the other bytes of an Ogg file.
	stream int64
	// coded is the number of bytes of that frame in the FLAC stream itself. It is 0 when size is 0.
	coded int64
	// largest is the size in bytes of the largest frame decoded.
	largest int64
	// waste is the work spent on frames that failed, less what the bytes and the frames since have
	// made up for.
	waste int64
	// resynced reports whether bytes that are not a whole frame were passed over to reach the frame decoded last.
	resynced bool
}

// Info describes the audio of a stream.
type Info struct {
	// SampleRate is the sample rate in Hz, or 0 when the stream does not give one.
	SampleRate int
	// Channels is the number of channels.
	Channels int
	// BitDepth is the number of bits per sample.
	BitDepth int
}

// Stats counts what a walk has met.
type Stats struct {
	// Frames is the number of frames decoded.
	Frames int64
	// Resyncs is the number of times that bytes which are not a whole frame were passed over to reach
	// the next one.
	Resyncs int64
	// Silenced is the number of samples given as silence in the place of damaged and missing frames.
	Silenced int64
}

// Current returns the offset of the frame decoded last.
//
// Returns:
//   - int64: the offset in the file, or where the walker moved since.
func (w *Walker) Current() int64 {
	return w.current
}

// Described reports whether the stream has a STREAMINFO that describes it.
//
// Returns:
//   - bool: whether it has one.
func (w *Walker) Described() bool {
	return w.streamInfo.Channels > 0
}

// End returns how the stream ended.
//
// Returns:
//   - error: nil while the stream goes on. [io.EOF] at its end, [io.ErrUnexpectedEOF] when it ends before the length
//     that STREAMINFO gives or inside a frame whose silence does not complete that length, or [source.ErrMarker] at
//     the marker of another stream. The length says nothing once the numbers of the frames have started again. An Ogg
//     stream with audio but without its last page then ends with [io.ErrUnexpectedEOF] too, and so does one that has
//     no such length. Where damage or bytes outside the pages can hide that page, it ends with [io.EOF].
func (w *Walker) End() error {
	return w.end
}

// First returns the offset of the first whole frame.
//
// Returns:
//   - int64: the offset in the file.
func (w *Walker) First() int64 {
	return w.first
}

// Fits reports whether a frame has the format of the stream.
//
// Parameters:
//   - header: the frame's header, with what STREAMINFO fills in.
//
// Returns:
//   - bool: whether it has.
func (w *Walker) Fits(header frame.Header) bool {
	return infoOf(header) == w.info
}

// Frame returns the frame decoded last.
//
// Returns:
//   - timeline.Frame: the frame, at the place that [Walker.Here] gives.
func (w *Walker) Frame() timeline.Frame {
	return timeline.Frame{Place: w.Here(), Header: w.Position.Last}
}

// Here returns the place of the frame decoded last.
//
// Returns:
//   - timeline.Place: where the frame starts, or a place after every other one when none was decoded since
//     the last move, or when the stream has ended.
func (w *Walker) Here() timeline.Place {
	if w.Position.Last.BlockSize == 0 {
		return timeline.Nowhere()
	}

	sample := w.Position.Step.First(w.Position.Last)

	return timeline.Place{Offset: w.current, Sample: sample, Stream: w.stream}
}

// Index returns the index of the next sample of the block, or of the one after an empty block.
//
// Returns:
//   - int64: the index.
func (w *Walker) Index() int64 {
	return w.Position.Next - w.Block.Left()
}

// Info describes the audio.
//
// Returns:
//   - Info: the format of the frames that Read gives next, or what STREAMINFO says of a stream with no frames.
func (w *Walker) Info() Info {
	return w.info
}

// Largest returns the size of the largest frame decoded.
//
// Returns:
//   - int64: the number of bytes.
func (w *Walker) Largest() int64 {
	return w.largest
}

// Past returns the place right after the frame decoded last.
//
// Returns:
//   - timeline.Place: where the frame ends, and the index of the first sample after it. The index also counts the
//     silence for damaged frames after that one when the stream has ended.
func (w *Walker) Past() timeline.Place {
	return timeline.Place{Offset: w.current + w.size, Sample: w.Position.Next, Stream: w.stream + w.coded}
}

// StreamInfo returns the STREAMINFO of the stream. After a change of format, it is the one that came with the new
// frames, if any.
//
// Returns:
//   - metadata.StreamInfo: what the stream declares, or the zero StreamInfo when [Walker.Described] reports false.
func (w *Walker) StreamInfo() metadata.StreamInfo {
	return w.streamInfo
}

// infoOf returns the format of a frame.
//
// Parameters:
//   - header: the frame's header, with what STREAMINFO fills in.
//
// Returns:
//   - Info: the format.
func infoOf(header frame.Header) Info {
	return Info{SampleRate: header.SampleRate, Channels: header.Channels, BitDepth: header.BitDepth}
}

// stated returns the format that STREAMINFO gives.
//
// Returns:
//   - Info: the format, or the zero Info without STREAMINFO.
func (w *Walker) stated() Info {
	return Info{SampleRate: w.streamInfo.SampleRate, Channels: w.streamInfo.Channels, BitDepth: w.streamInfo.BitDepth}
}
