// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// Sizes of the files that the tests seek in.
const (
	// seekFrames is the number of frames.
	seekFrames = 300
	// seekBlock is the number of samples in a frame.
	seekBlock = 500
)

// TestSeek checks that a seek gives the samples that a decode from the start gives, in files of every
// kind.
//
// It seeks to random samples, and to those around each place where the decode skips some.
func TestSeek(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(40, 2, seekFrames, seekBlock)

	var points, backward []flactest.SeekPoint

	offset, harmed := uint64(0), slices.Clone(made.Frames)

	for at, whole := range made.Frames {
		if at%50 == 0 {
			sample := uint64(at * seekBlock)
			points = append(points, flactest.SeekPoint{Sample: sample, Offset: offset, BlockSize: seekBlock})
			backward = append(backward, flactest.SeekPoint{Sample: sample, Offset: 700000 - offset, BlockSize: seekBlock})
		}

		if at%60 < 3 || at > seekFrames-3 {
			harmed[at] = flactest.Damaged(whole)
		}

		offset += uint64(len(whole))
	}

	outside := flactest.SeekPoint{Sample: 9, Offset: math.MaxInt64, BlockSize: 1}
	info := flactest.FixedInfo(seekBlock, 0)
	junk := make([]byte, 150000)

	// The file with a change of format plays up to that change. Every other one plays to its end.
	for name, file := range map[string][]byte{
		"no seek table":          append(slices.Clone(info), made.From(0)...),
		"seek table":             append(flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(points...)), made.From(0)...),
		"seek table of zeros":    append(flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(make([]flactest.SeekPoint, 20)...)), made.From(0)...),
		"seek table backward":    append(flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(backward...)), made.From(0)...),
		"point outside the file": append(flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(outside)), made.From(0)...),
		"variable block size":    append(flactest.VariableInfo(44100, 2, 16), flactest.VariableRecording(true).From(0)...),
		"old variable":           append(flactest.VariableInfo(44100, 2, 16), flactest.VariableRecording(false).From(0)...),
		"damaged frames":         append(slices.Clone(info), slices.Concat(harmed...)...),
		"long gap":               slices.Concat(info, made.Part(0, 100), made.From(180)),
		"joined midway":          made.From(60),
		"junk":                   slices.Concat(made.From(0)[:200000], junk, made.From(0)[200000:], junk),
		"one frame":              made.Frames[0],
		"change of format":       append(made.From(0), flactest.FixedRecording(41, 1, 600, seekBlock).From(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := startFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			end := io.EOF
			if name == "change of format" {
				end = ErrFormatChanged
			}

			indexes, samples, err := flactest.ReadGroups(walker.Read, walker.Index, walker.Info().Channels, math.MaxInt)
			require.Equal(t, end, err)

			length := walker.Position.Limit.Sample
			assert.Equal(t, indexes[len(indexes)-1]+1, length)

			targets := []int64{0, 1, length - 1, length}

			for at := range indexes[1:] {
				if indexes[at+1] != indexes[at]+1 {
					targets = append(targets, indexes[at], indexes[at]+1, indexes[at+1]-1, indexes[at+1])
				}
			}

			random := rand.New(rand.NewPCG(1, 2))
			for range 40 {
				targets = append(targets, random.Int64N(length))
			}

			for _, target := range targets {
				require.NoError(t, seek(t.Context(), walker, target))

				next, _ := slices.BinarySearch(indexes, target)
				if next == len(indexes) {
					_, err = walker.Read(make([]int32, 2))
					require.Equal(t, end, err)

					continue
				}

				require.Equal(t, indexes[next], walker.Index(), "seek to %d", target)

				got := make([]int32, 2*3*seekBlock)

				read, err := walker.Read(got)
				require.NoError(t, err)

				want := samples[2*next:]
				require.Equal(t, want[:min(len(want), len(got))], got[:read], "seek to %d", target)
			}
		})
	}
}

// TestLocateParts checks a file whose stream goes on after frames that are none of its own. A seek keeps to the parts that
// hold the stream. The samples between them are silent, and lead to the first frame of the second part.
func TestLocateParts(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := flactest.FixedRecording(47, 2, 40, size), flactest.FixedRecording(48, 2, 40, size)
	file := slices.Concat(made.Part(0, 20), other.Part(2, 10), made.From(23))

	walker, err := startFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// The seek meets numbers that go down.
	fits, err := walker.Locate(t.Context(), 23*size)
	require.NoError(t, err)
	require.False(t, fits)

	last, split := int64(len(made.Part(0, 19))), int64(len(made.Part(0, 20)))
	low := split + int64(len(other.Part(2, 10)))

	start, limit := walker.Position.Start, walker.Position.Limit
	walker.Parts = []timeline.Part{
		{Low: start, High: timeline.Place{Offset: split, Sample: 20 * size, Stream: 0}, Before: start},
		{
			Low: timeline.Place{Offset: low, Sample: 23 * size, Stream: 0}, High: limit,
			Before: timeline.Place{Offset: last, Sample: 19 * size, Stream: 0},
		},
	}

	for _, sample := range []int64{0, 20*size - 1, 23 * size, 39*size + 5} {
		require.NoError(t, seek(t.Context(), walker, sample))
		assert.Equal(t, sample, walker.Index())

		got := make([]int32, 2)

		_, err = walker.Read(got)
		require.NoError(t, err)
		assert.Equal(t, made.Samples[2*sample:2*sample+2], got, "sample %d", sample)
	}
}

// TestLocateGap checks a seek between two parts of a file. The frames in between are damaged, so the samples there are
// silent, and the bytes passed over count once.
func TestLocateGap(t *testing.T) {
	t.Parallel()

	const size = 2000

	made := flactest.FixedRecording(49, 2, 40, size)
	lost := make([]byte, len(made.Part(20, 23)))
	file := slices.Concat(made.Part(0, 20), lost, made.From(23))

	for _, fails := range []bool{true, false} {
		source := flactest.NewBrittleFile(file)

		walker, err := startFile(t.Context(), source)
		require.NoError(t, err)

		start := walker.Position.Start
		walker.Parts = []timeline.Part{
			{Low: start, High: place(made, 20, size), Before: start},
			{Low: place(made, 23, size), High: walker.Position.Limit, Before: place(made, 19, size)},
		}
		before := walker.Stats

		if fails {
			source.Reads = 0

			require.ErrorIs(t, seek(t.Context(), walker, 21*size), flactest.ErrBroken)
			assert.Equal(t, before, walker.Stats)

			continue
		}

		require.NoError(t, seek(t.Context(), walker, 21*size))
		assert.Equal(t, int64(21*size), walker.Index())
		assert.Equal(t, Stats{Frames: before.Frames + 1, Resyncs: before.Resyncs + 1, Silenced: 2 * size}, walker.Stats)

		got, err := flactest.ReadAll(walker.Read, 1000)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, append(make([]int32, 2*2*size), made.Samples[2*23*size:]...), got)
	}
}

// TestSeekStats checks that what a seek passes over on its way is not counted, wherever it starts. Silence
// that it leads into is.
func TestSeekStats(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(42, 2, seekFrames, seekBlock)
	made.Frames[200] = flactest.Damaged(made.Frames[200])

	walker, err := startFile(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)
	assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: 0}, walker.Stats)

	require.NoError(t, seek(t.Context(), walker, 100*500+3))
	assert.Equal(t, Stats{Frames: 2, Resyncs: 0, Silenced: 0}, walker.Stats)

	for at, start := range []int64{0, 150, 199, 201, 250} {
		require.NoError(t, seek(t.Context(), walker, start*500))
		require.NoError(t, seek(t.Context(), walker, 201*500+3))
		assert.Equal(t, Stats{Frames: int64(4 + 2*at), Resyncs: 0, Silenced: 0}, walker.Stats, "from frame %d", start)
	}

	require.NoError(t, seek(t.Context(), walker, 200*500+100))
	assert.Equal(t, Stats{Frames: 13, Resyncs: 1, Silenced: 400}, walker.Stats)

	// Nothing before the first sample is left out.
	walker, err = startFile(t.Context(), bytes.NewReader(append(make([]byte, 99), made.From(0)...)))
	require.NoError(t, err)
	assert.Equal(t, Stats{Frames: 1, Resyncs: 1, Silenced: 0}, walker.Stats)
}

// TestPositionLate checks a stream that lacks frames after each of its first three. The frames after those are the
// first ones that show that the numbers count frames, although STREAMINFO says otherwise.
func TestPositionLate(t *testing.T) {
	t.Parallel()

	stream := flactest.VariableInfo(44100, 2, 16)
	for _, number := range []uint64{0, 40, 80, 81, 82} {
		stream = append(stream, flactest.Noise(223, 2, 16, 16).Frame(number)...)
	}

	walker, err := startFile(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	length := walker.Position.Limit.Sample
	assert.Equal(t, int64(83*16), length)
}

// TestRecount checks that only the next eight headers after a frame can show what its number counts, and that they stay
// unused.
func TestRecount(t *testing.T) {
	t.Parallel()

	const size = 16

	made := &flactest.Recording{Frames: nil, Samples: nil}
	for _, number := range []uint64{0, 100, 200, 300, 400, 500, 600, 700, 800, 900, 901} {
		part := flactest.Noise(number, 1, size, 16)
		made.Add(part, part.Header(number))
	}

	walker, err := startFile(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)

	// The numbers count samples until two in a row show that they count frames.
	for at, want := range map[int]int64{1: 100, 2: 200 * size, 9: 900 * size, 10: 901} {
		walker.Position.Found = 1
		walker.MoveTo(timeline.Place{Offset: int64(at * len(made.Frames[0])), Sample: timeline.Unknown})
		require.NoError(t, walker.Next(t.Context(), source.NoLimit))

		found, err := walker.Recount(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, found.Sample, "frame %d", at)
		assert.Equal(t, walker.Current()+walker.size, walker.Source.Place().Offset, "frame %d", at)
	}
}

// TestRecountFailure checks that a read error in the search for the next header is given, and that this search goes on
// after a copy of the marker and of STREAMINFO.
func TestRecountFailure(t *testing.T) {
	t.Parallel()

	const size = 20_000

	info, made := flactest.FixedInfo(size, 0), flactest.FixedRecording(50, 2, 4, size)
	// The bytes after the second frame take another read.
	file := flactest.NewBrittleFile(slices.Concat(info, made.Part(0, 2), make([]byte, 40_000), info, made.From(2)))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	walker.Source.StopAtMarkers(walker.First())

	require.NoError(t, walker.Next(t.Context(), source.NoLimit))

	file.Reads = 0

	_, err = walker.Recount(t.Context())
	require.ErrorIs(t, err, flactest.ErrBroken)

	file.Reads = math.MaxInt

	found, err := walker.Recount(t.Context())
	require.NoError(t, err)
	assert.Equal(t, walker.Frame(), found)
	assert.Greater(t, walker.Source.Place().Offset, walker.Past().Offset, "after the marker")
}

// TestSeekStartStats checks that a seek to the start counts no bytes that an earlier one has passed over.
func TestSeekStartStats(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(158, 2, 600, 80)
	file := slices.Concat(flactest.FixedInfo(80, 0), made.Part(100, 300), make([]byte, 5000), made.From(330))

	walker, err := startFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, seek(t.Context(), walker, 330*80))

	want := walker.Stats

	require.NoError(t, seek(t.Context(), walker, 0))

	want.Frames++
	assert.Equal(t, want, walker.Stats)
}

// TestSeekOn checks that a short seek forward goes on from the current frame without a move in the file.
func TestSeekOn(t *testing.T) {
	t.Parallel()

	const size = 500

	made := flactest.FixedRecording(42, 2, 20, size)
	file := flactest.NewBrittleFile(made.From(0))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)
	require.NoError(t, seek(t.Context(), walker, 5*size))

	file.Seeks = 0

	require.NoError(t, seek(t.Context(), walker, 8*size-1))

	samples := make([]int32, 2)

	_, err = walker.Read(samples)
	require.NoError(t, err)
	assert.Equal(t, made.Samples[2*(8*size-1):2*8*size], samples)
}
