// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// partBlock is the number of samples in a frame of the streams that the files here start with.
const partBlock = 80

// frameBytes is the size of each frame in the stretches that rowOf makes.
const frameBytes = 100

// endingContext is a context that is canceled after some checks.
type endingContext struct {
	context.Context //nolint:containedctx // It stands in for the context.

	// checks is the number of checks until it is canceled.
	checks int
}

// outcome is what a stream decodes to.
type outcome struct {
	// end is the error that ended the walk.
	end error
	// samples holds the samples.
	samples []int32
	// info is the format.
	info walk.Info
	// stats counts the frames and the damage.
	stats walk.Stats
	// length is the length that Measure finds, or 0.
	length int64
}

// strays tells which frames of a stream are replaced by foreign ones.
type strays struct {
	// frames is the number of frames in the stream.
	frames int
	// at is the number of the first frame replaced.
	at int
	// long is how many frames are.
	long int
	// from is the number of the first foreign frame.
	from int
	// block is the number of samples in a foreign frame.
	block int
}

// Err counts the checks.
func (c *endingContext) Err() error {
	c.checks--
	if c.checks < 0 {
		return context.Canceled
	}

	return nil
}

// parts returns the stream without foreign frames, and the frames of the file.
func (s strays) parts() (*flactest.Recording, [][]byte) {
	made, foreign := flactest.FixedRecording(158, 2, s.frames, partBlock), flactest.FixedRecording(159, 2, s.from+s.long, s.block)

	return made, slices.Concat(made.Frames[:s.at], foreign.Frames[s.from:], made.Frames[s.at+s.long:])
}

// requireAt checks that a seek leads to a sample of a stream and that Read gives it.
func requireAt(t *testing.T, walker *walk.Walker, made *flactest.Recording, sample int64, message string) {
	t.Helper()

	require.NoError(t, Find(t.Context(), walker, sample), message)
	require.Equal(t, sample, walker.Index(), message)

	got := make([]int32, 2)

	_, err := walker.Read(got)
	require.NoError(t, err, message)
	require.Equal(t, made.Samples[2*sample:2*sample+2], got, "%s: sample %d", message, sample)
}

// quietStream returns a stereo stream of 16-bit noise that starts with silence.
//
// Parameters:
//   - seed: the seed of the noise.
//   - silent: the number of silent frames.
//   - frames: the number of all frames.
//   - size: the number of samples in each channel of a frame.
//
// Returns:
//   - *flactest.Recording: the stream.
func quietStream(seed uint64, silent, frames, size int) *flactest.Recording {
	made := flactest.FixedRecording(seed, 2, frames, size)

	clear(made.Samples[:2*silent*size])

	for number := range silent {
		made.Frames[number] = flactest.Silence(2, size).Frame(uint64(number))
	}

	return made
}

// surveyOf returns a survey of stretches whose frames all have 80 samples and 100 bytes.
//
// Parameters:
//   - origins: the index of the origin of each stretch. Those after the last index have none yet.
//   - ranges: the first number of each stretch and the one after its last. No bytes lie between two stretches.
//
// Returns:
//   - *survey: the survey.
func surveyOf(origins []int, ranges ...[2]int64) *survey {
	found := &survey{traced: len(origins), origins: []origin{{}}}
	found.within.Lost = ranges[0][0] * partBlock

	var offset int64

	for _, each := range ranges {
		headers := make([]frame.Header, 0, each[1]-each[0])
		for number := each[0]; number < each[1]; number++ {
			headers = append(headers, numbered(number, partBlock, false))
		}

		row := rowOf(offset, partBlock, headers...)
		offset = row.end.Offset

		found.stretches = append(found.stretches, row)
	}

	for at := 1; at < len(origins); at++ {
		found.assign(at, origins[at])
	}

	return found
}

// rowOf returns a stretch of frames that take up 100 bytes each.
//
// Parameters:
//   - offset: where the first one starts.
//   - step: what their numbers count.
//   - headers: their headers.
//
// Returns:
//   - stretch: the stretch.
func rowOf(offset int64, step timeline.Numbering, headers ...frame.Header) stretch {
	row := stretch{step: step}
	row.first = timeline.Frame{Offset: offset, Sample: headers[0].FirstSample(int(step)), Stream: offset, Header: headers[0]}

	for at, header := range headers {
		from := offset + int64(at)*frameBytes

		row.add(timeline.Frame{Offset: from, Stream: from, Header: header})
	}

	row.end.Offset += frameBytes
	row.end.Stream = row.end.Offset
	row.until = row.end.Offset

	return row
}

// thin returns so many frames of a stream, with two missing after each.
//
// Parameters:
//   - frames: the frames of the stream.
//   - count: how many.
//
// Returns:
//   - [][]byte: the frames that are left.
func thin(frames [][]byte, count int) [][]byte {
	kept := make([][]byte, 0, count)
	for at := range count {
		kept = append(kept, frames[3*at])
	}

	return kept
}

// readsOf returns how many reads Measure takes.
//
// Parameters:
//   - t: the test.
//   - file: the file.
//   - size: the most bytes that one read gives.
//
// Returns:
//   - int: the number of reads.
func readsOf(t *testing.T, file []byte, size int) int {
	t.Helper()

	const most = 1 << 30

	input := &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: most, Size: size}

	_, err := openFile(t.Context(), input)
	require.NoError(t, err)

	return most - input.Left
}

// checkLength checks the length that Measure finds in a file.
//
// Parameters:
//   - t: the test.
//   - file: the file.
//   - want: the length in samples.
//   - message: what testify adds to a failure, as a format and its arguments.
//
// Returns:
//   - *walk.Walker: the walker of the file.
func checkLength(t *testing.T, file []byte, want int64, message ...any) *walk.Walker {
	t.Helper()

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err, message...)
	assert.Equal(t, want, walker.Position.Limit.Sample, message...)

	return walker
}

// requireReadErrors checks that Measure gives the error of every read that fails, one at a time.
//
// Parameters:
//   - t: the test.
//   - file: the file.
//   - size: the most bytes that one read gives.
//
// Returns:
//   - *walk.Walker: the walker of the file once no read fails.
//   - int: the number of reads that have failed.
func requireReadErrors(t *testing.T, file []byte, size int) (*walk.Walker, int) {
	t.Helper()

	for left := 1; ; left++ {
		input := &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: left, Size: size}

		walker, err := openFile(t.Context(), input)
		if input.Left > 0 {
			require.NoError(t, err)

			return walker, left - 1
		}

		require.ErrorIs(t, err, flactest.ErrBroken, "read %d", left)
	}
}

// numbered returns the header of a frame.
func numbered(number int64, blockSize int, variable bool) frame.Header {
	return frame.Header{
		Number: number, SampleRate: 44100, BlockSize: blockSize, Channels: 2, BitDepth: 16, Size: 8,
		Decorrelation: frame.Independent, Variable: variable,
	}
}

// openBoth starts a stream that comes in pieces, as from a network, and a file with the same bytes.
func openBoth(t *testing.T, stream []byte) []*walk.Walker {
	t.Helper()

	pieces := &flactest.HiccupFile{Reader: bytes.NewReader(stream), Left: 0, Size: flactest.ReadSize / 2}

	streamed, err := openStream(t.Context(), pieces)
	require.NoError(t, err)

	file, err := openFile(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	return []*walk.Walker{streamed, file}
}

// openFile starts a file and measures the stream in it.
func openFile(ctx context.Context, src io.ReadSeeker) (*walk.Walker, error) {
	file, err := source.NewFile(ctx, src)
	if err != nil {
		return nil, err
	}

	walker := new(walk.Walker)

	err = walker.Start(ctx, file)
	if err != nil {
		return nil, err
	}

	err = Measure(ctx, walker)
	if err != nil {
		return nil, err
	}

	return walker, nil
}

// openStream starts a stream that cannot seek.
func openStream(ctx context.Context, src io.Reader) (*walk.Walker, error) {
	walker := new(walk.Walker)

	err := walker.Start(ctx, source.New(ctx, src))
	if err != nil {
		return nil, err
	}

	return walker, nil
}

// play decodes a stream from where the walker stands.
func play(walker *walk.Walker) outcome {
	samples, end := flactest.ReadAll(walker.Read, 1000*walker.Info().Channels)

	return outcome{
		end: end, samples: samples, info: walker.Info(), stats: walker.Stats, length: walker.Position.Limit.Sample,
	}
}
