// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/survey"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Decoder decodes a FLAC stream into samples.
//
// It is not safe for concurrent use.
type Decoder struct {
	// walk goes through the frames of the stream.
	walk walk.Walker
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

// Stats counts what decoding a stream has met.
//
// Damage never ends a stream. Resyncs and Silenced say what it cost.
type Stats struct {
	// Frames is the number of frames decoded.
	Frames int64
	// Resyncs is the number of times that bytes which are not a whole frame were passed over to reach
	// the next one.
	Resyncs int64
	// Silenced is the number of samples given as silence in the place of damaged and missing frames.
	Silenced int64
}

// Errors of a decoder.
var (
	// ErrNoStream means that a reader holds no FLAC stream.
	ErrNoStream = walk.ErrNoStream
	// ErrFormatChanged means that the next samples have another sample rate, number of channels or bit depth.
	// [Decoder.Info] already describes them, and the next [Decoder.Read] gives them.
	ErrFormatChanged = walk.ErrFormatChanged
	// ErrNotSeekable means that the decoder is not from [Open].
	ErrNotSeekable = errors.New("stream cannot seek")
	// ErrOutOfRange means that a sample to seek to is not in the stream.
	ErrOutOfRange = errors.New("sample outside the stream")
)

// Open opens a file for decoding from its start, and finds its length.
//
// It finds the audio as [OpenStream] does. The length comes from the frames, since STREAMINFO can be wrong. The
// decoder does not close src.
//
// Parameters:
//   - ctx: cancels the search for the first frame and for the end of the stream.
//   - src: the file.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the file ends inside its metadata, a read or
//     seek error, or the context's error.
func Open(ctx context.Context, src io.ReadSeeker) (*Decoder, error) {
	file, err := source.NewFile(ctx, src)
	if err != nil {
		return nil, err
	}

	decoder := new(Decoder)

	err = decoder.walk.Start(ctx, file)
	if err != nil {
		return nil, err
	}

	err = survey.Measure(ctx, &decoder.walk)
	if err != nil {
		return nil, err
	}

	return decoder, nil
}

// OpenStream opens a stream for decoding. It can be a native stream or the first FLAC stream in an Ogg file.
//
// It reads STREAMINFO and the first seek point, steps over the other metadata and decodes the first whole frame.
// A stream that is joined midway starts at that frame. The stream can start after other bytes. The decoder does
// not close src.
//
// Damaged frames before the first whole one give silence when the stream has STREAMINFO, and their bytes or
// headers account for the gap. After a damaged frame whose header is whole, frames can also be missing without a
// trace, up to the limits of [Decoder.Read]. The gap starts at sample 0, or at the sample that the seek table names
// for the first frame. When a stream is joined inside its very first frame, the rest of that is a damaged frame too.
//
// Parameters:
//   - ctx: cancels the search for the first frame.
//   - src: the stream.
//
// Returns:
//   - *Decoder: the decoder, at the first sample.
//   - error: [ErrNoStream], [io.ErrUnexpectedEOF] when the stream ends inside the metadata, a read error, or
//     the context's error.
func OpenStream(ctx context.Context, src io.Reader) (*Decoder, error) {
	decoder := new(Decoder)

	err := decoder.walk.Start(ctx, source.New(ctx, src))
	if err != nil {
		return nil, err
	}

	return decoder, nil
}

// Info describes the samples that Read gives next. It only changes when Read gives [ErrFormatChanged], or when a seek
// goes back to the format that the file starts with.
//
// The frames decide, since STREAMINFO can be wrong. STREAMINFO describes a stream with no frames.
//
// Returns:
//   - Info: the sample rate, the number of channels and the bit depth.
func (d *Decoder) Info() Info {
	return Info(d.walk.Info())
}

// Len returns the length of the stream that a file starts with.
//
// It counts each group of channels as one sample. Only [Open] finds it.
//
// Read gives more samples than that in two cases. Another stream can follow, as where one file follows another. The
// stream can also repeat some of its frames, as where a download has started again.
//
// The length ends where the format changes, although Read goes on there.
//
// Returns:
//   - int64: the number of samples from the start of the stream to its end.
//   - bool: whether the length is known, which is true for a decoder from [Open].
func (d *Decoder) Len() (int64, bool) {
	return d.walk.Position.Limit.Sample, d.walk.Source.Seekable()
}

// Position returns the index of the sample that Read gives next.
//
// It counts each group of channels as one sample. The frames say where they belong, so a stream that
// is joined midway starts at the index that its first frame gives. Where another stream follows, the index
// starts again with its numbers.
//
// Returns:
//   - int64: the index, from 0 for the first sample of the stream.
func (d *Decoder) Position() int64 {
	return d.walk.Index()
}

// Read decodes the next samples into dst.
//
// Samples are interleaved. Each group holds one sample of every channel, in the order of the
// stream's channels. Read fills dst with whole groups and gives fewer only when the stream ends or a
// read fails. It leaves the rest of a dst that does not divide into groups alone.
//
// Samples keep the stream's bit depth, so a 16-bit stream gives values from -32768 to 32767.
//
// Damaged and missing frames give silence of the same length, so every later sample keeps its place.
// Frames that are missing without a trace give silence for at most 5 seconds and at most 50 blocks. One whole block
// always counts, even when it is longer than 5 seconds. After a longer gap, [Decoder.Position] jumps ahead.
// Before the first whole frame, the whole gap gives silence or none of it does, as [OpenStream] describes.
//
// A last frame that is damaged or cut gives silence too. When that completes the length in STREAMINFO, the
// stream ends with [io.EOF], and only [Decoder.Stats] shows the loss. The length says nothing once the numbers of
// the frames have started again, as where another stream follows. An end inside a frame is then always an error.
//
// Read goes on with another stream that follows. Where the sample rate, the number of channels or the bit depth
// changes, it gives [ErrFormatChanged] once, after the last sample before the change. The next Read goes on with the
// new format. Damaged frames of the new format before its first whole one give no silence. They only count in
// [Decoder.Stats].
//
// After a read error, the next Read goes on from the same place.
//
// Parameters:
//   - dst: where the samples go. It needs room for one group.
//
// Returns:
//   - int: the number of samples decoded, counting every channel.
//   - error: [io.EOF] after the last sample, unwrapped, or [io.ErrUnexpectedEOF] when the stream ends
//     before the length that STREAMINFO gives, or inside a frame whose silence does not complete that length. An Ogg
//     stream with audio but without its last page gives it too, unless it ends at that length or damage or other
//     bytes at the end can hide that page.
//     [ErrFormatChanged], unwrapped, when the next samples have another format. [io.ErrShortBuffer] when dst is too
//     small for a group, or a read error.
func (d *Decoder) Read(dst []int32) (int, error) {
	return d.walk.Read(dst)
}

// Seek moves to a sample, so that Read gives it next.
//
// The samples Read gives from there are those that a Read from the start gives. A seek into the part
// of a gap that Read skips moves to the next sample that Read gives. Seeking to the length that
// [Decoder.Len] gives moves to the end, and Read can go on past it as described there. When another stream
// follows in the file, an index still names a sample of the first one. So it does when a damaged file holds
// frames of another stream between those of its own. After a change of format, a seek goes back to the format that the
// file starts with.
//
// It uses the seek table when there is one and searches the file otherwise. It relies on frames that
// it has decoded, never on the seek table alone. The first seek that finds such damage reads the whole file.
// When a seek fails, the decoder stays where it was.
//
// Parameters:
//   - ctx: cancels the search.
//   - sample: the index of the sample. It counts each group of channels as one sample.
//
// Returns:
//   - error: [ErrNotSeekable], [ErrOutOfRange], a read or seek error, or the context's error.
func (d *Decoder) Seek(ctx context.Context, sample int64) error {
	if !d.walk.Source.Seekable() {
		return ErrNotSeekable
	}

	if sample < 0 || sample > d.walk.Position.Limit.Sample {
		return fmt.Errorf("seek to sample %d of %d: %w", sample, d.walk.Position.Limit.Sample, ErrOutOfRange)
	}

	return survey.Find(ctx, &d.walk, sample)
}

// Stats returns the counts of what decoding has met since the stream was opened.
//
// What comes before the sample that a seek goes to is not counted.
//
// Returns:
//   - Stats: the counts.
func (d *Decoder) Stats() Stats {
	return Stats(d.walk.Stats)
}

// StreamInfo returns the STREAMINFO of the stream as it is, although the frames can contradict it.
//
// [Decoder.Info] gives the format of the frames, and [Decoder.Len] the length that they show. The number of samples
// here is 0 when it is unknown. It counts from the start of the stream, also when the stream is joined midway.
//
// The values stay the same when Read goes on with another stream of the same format. After [ErrFormatChanged], they are
// those of the STREAMINFO that comes with the new samples. A stream can change its format without a new one.
//
// Returns:
//   - metadata.StreamInfo: the values as they are in the stream.
//   - bool: whether the stream has a STREAMINFO that can be read.
func (d *Decoder) StreamInfo() (metadata.StreamInfo, bool) {
	return d.walk.StreamInfo(), d.walk.Described()
}
