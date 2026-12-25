// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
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

	made := fixedStream(40, 2, seekFrames, seekBlock)

	var points, backward []flactest.SeekPoint

	offset, harmed := uint64(0), slices.Clone(made.frames)

	for at, whole := range made.frames {
		if at%50 == 0 {
			sample := uint64(at * seekBlock)
			points = append(points, flactest.SeekPoint{Sample: sample, Offset: offset, BlockSize: seekBlock})
			backward = append(backward, flactest.SeekPoint{Sample: sample, Offset: 700000 - offset, BlockSize: seekBlock})
		}

		if at%60 < 3 || at > seekFrames-3 {
			harmed[at] = damaged(whole)
		}

		offset += uint64(len(whole))
	}

	outside := flactest.SeekPoint{Sample: 9, Offset: math.MaxInt64, BlockSize: 1}
	info := fixedInfo(seekBlock, 0)
	junk := make([]byte, 150000)

	for name, file := range map[string][]byte{
		"no seek table":          append(slices.Clone(info), made.from(0)...),
		"seek table":             append(seekTable(points...), made.from(0)...),
		"seek table of zeros":    append(seekTable(make([]flactest.SeekPoint, 20)...), made.from(0)...),
		"seek table backward":    append(seekTable(backward...), made.from(0)...),
		"point outside the file": append(seekTable(outside), made.from(0)...),
		"variable block size":    append(streamInfo(44100, 2, 16), variableStream(true).from(0)...),
		"old variable":           append(streamInfo(44100, 2, 16), variableStream(false).from(0)...),
		"damaged frames":         append(slices.Clone(info), slices.Concat(harmed...)...),
		"long gap":               slices.Concat(info, slices.Concat(made.frames[:100]...), made.from(180)),
		"joined midway":          made.from(60),
		"junk":                   slices.Concat(made.from(0)[:200000], junk, made.from(0)[200000:], junk),
		"one frame":              made.frames[0],
		"change of format":       append(made.from(0), fixedStream(41, 1, 600, seekBlock).from(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			indexes, samples, err := decodeGroups(decoder, math.MaxInt)
			require.Equal(t, io.EOF, err)

			length, _ := decoder.Len()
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
				require.NoError(t, decoder.Seek(t.Context(), target))

				next, _ := slices.BinarySearch(indexes, target)
				if next == len(indexes) {
					_, err = decoder.Read(make([]int32, 2))
					require.Equal(t, io.EOF, err)

					continue
				}

				require.Equal(t, indexes[next], decoder.Position(), "seek to %d", target)

				got := make([]int32, 2*3*seekBlock)

				read, err := decoder.Read(got)
				require.NoError(t, err)

				want := samples[2*next:]
				require.Equal(t, want[:min(len(want), len(got))], got[:read], "seek to %d", target)
			}
		})
	}
}

// TestSeekStats checks that what a seek passes over on its way is not counted, wherever it starts. Silence
// that it leads into is.
func TestSeekStats(t *testing.T) {
	t.Parallel()

	made := fixedStream(42, 2, seekFrames, seekBlock)
	made.frames[200] = damaged(made.frames[200])

	decoder, err := Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)
	assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: 0}, decoder.Stats())

	require.NoError(t, decoder.Seek(t.Context(), 100*500+3))
	assert.Equal(t, Stats{Frames: 2, Resyncs: 0, Silenced: 0}, decoder.Stats())

	for at, start := range []int64{0, 150, 199, 201, 250} {
		require.NoError(t, decoder.Seek(t.Context(), start*500))
		require.NoError(t, decoder.Seek(t.Context(), 201*500+3))
		assert.Equal(t, Stats{Frames: int64(4 + 2*at), Resyncs: 0, Silenced: 0}, decoder.Stats(), "from frame %d", start)
	}

	require.NoError(t, decoder.Seek(t.Context(), 200*500+100))
	assert.Equal(t, Stats{Frames: 13, Resyncs: 1, Silenced: 400}, decoder.Stats())

	// Nothing before the first sample is left out.
	decoder, err = Open(t.Context(), bytes.NewReader(append(make([]byte, 99), made.from(0)...)))
	require.NoError(t, err)
	assert.Equal(t, Stats{Frames: 1, Resyncs: 1, Silenced: 0}, decoder.Stats())
}

// TestSeekErrors checks which seeks a decoder refuses.
func TestSeekErrors(t *testing.T) {
	t.Parallel()

	made := fixedStream(43, 2, 3, 80)

	decoder, err := OpenStream(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)
	require.Equal(t, ErrNotSeekable, decoder.Seek(t.Context(), 0))

	decoder, err = Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)

	for _, sample := range []int64{-1, 241, math.MaxInt64} {
		require.ErrorIs(t, decoder.Seek(t.Context(), sample), ErrOutOfRange)
	}

	got, err := readAll(t, decoder, 64)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.samples, got)
}

// TestSeekFailure checks that a seek that fails leaves the decoder where it was, within a frame, in
// silence, between two frames and at the end.
func TestSeekFailure(t *testing.T) {
	t.Parallel()

	made := fixedStream(44, 2, seekFrames, seekBlock)
	made.frames[20] = damaged(made.frames[20])

	want := slices.Clone(made.samples)
	clear(want[2*20*500 : 2*21*500])

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	file := &brittleFile{Reader: bytes.NewReader(made.from(0)), reads: math.MaxInt, seeks: math.MaxInt}

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)

	for _, stand := range []int64{0, 7, 499, 500, 20*500 + 9, 299 * 500, 300 * 500} {
		for name, fail := range map[string]func() error{
			"canceled": func() error { return decoder.Seek(canceled, 100000) },
			"read": func() error {
				file.reads = 0

				return decoder.Seek(t.Context(), 100000)
			},
			"seek": func() error {
				file.seeks = 0

				return decoder.Seek(t.Context(), 100000)
			},
		} {
			require.NoError(t, decoder.Seek(t.Context(), stand))

			err = fail()
			require.Error(t, err)

			if name == "canceled" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, errBroken)
			}

			assert.Equal(t, stand, decoder.Position(), name)

			file.reads, file.seeks = math.MaxInt, math.MaxInt

			got := make([]int32, 2*1100)
			read, err := decoder.Read(got)

			if stand == 300*500 {
				require.Equal(t, io.EOF, err)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, want[2*stand:min(2*(stand+1100), int64(len(want)))], got[:read], "%s at %d", name, stand)
		}
	}
}

// TestSeekFailureInSilence checks that a decoder goes on after a seek that fails as if there had been
// none, when it stands in silence that the next whole frame alone does not explain.
func TestSeekFailureInSilence(t *testing.T) {
	t.Parallel()

	const stand = 90

	made, short := fixedStream(46, 2, 3, 80), noise(47, 2, 16, 16)
	first, second := made.frames[0], damaged(made.frames[1])
	header := short.header(2080)
	header.Variable = true

	for name, frames := range map[string][]byte{
		"missing frame":                      slices.Concat(first, made.frames[2]),
		"damaged end":                        slices.Concat(first, second),
		"damaged frame before other formats": slices.Concat(first, second, noise(48, 1, 80, 16).frame(2)),
		"long gap before a short block":      slices.Concat(first, header.Frame(short.subframes())),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			var stats [2]Stats

			for failures := range stats {
				decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(80, 0), frames...)))
				require.NoError(t, err)
				require.NoError(t, decoder.Seek(t.Context(), stand))

				for range failures {
					require.ErrorIs(t, decoder.Seek(canceled, 0), context.Canceled)
				}

				length, _ := decoder.Len()
				got, err := readAll(t, decoder, 64)
				require.Equal(t, io.EOF, err)
				assert.Len(t, got, int(2*(length-stand)))

				stats[failures] = decoder.Stats()
			}

			assert.Equal(t, stats[0], stats[1])
		})
	}
}

// TestSeekFailures checks that a second seek that fails does not lose the place that the first one kept,
// however far the first one came.
func TestSeekFailures(t *testing.T) {
	t.Parallel()

	made := fixedStream(45, 2, seekFrames, seekBlock)

	for reads := 0; ; reads++ {
		file := &brittleFile{Reader: bytes.NewReader(made.from(0)), reads: math.MaxInt, seeks: math.MaxInt}

		decoder, err := Open(t.Context(), file)
		require.NoError(t, err)
		require.NoError(t, decoder.Seek(t.Context(), 7))

		file.reads = reads

		err = decoder.Seek(t.Context(), 100000)
		if err == nil {
			assert.Greater(t, reads, 1)

			break
		}

		require.ErrorIs(t, decoder.Seek(t.Context(), 100000), errBroken)

		file.reads = math.MaxInt
		got := make([]int32, 2*1100)

		_, err = decoder.Read(got)
		require.NoError(t, err)
		assert.Equal(t, made.samples[2*7:2*1107], got, "%d reads", reads)
	}
}

// TestHere checks where the frame decoded last starts, and that the end of the stream leaves no such place.
func TestHere(t *testing.T) {
	t.Parallel()

	none := place{offset: unknown, sample: unknown}
	audio := fixedStream(42, 2, seekFrames, seekBlock).from(0)

	for _, file := range [][]byte{audio, slices.Concat(audio, noise(41, 1, seekBlock, 16).frame(seekFrames))} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)
		require.NoError(t, decoder.Seek(t.Context(), 7*seekBlock+1))
		assert.Equal(t, place{offset: decoder.current, sample: 7 * seekBlock, stream: decoder.stream}, decoder.here())

		_, _, err = decodeGroups(decoder, math.MaxInt)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, none, decoder.here())
	}
}

// TestSeekOn checks that a short seek forward goes on from the current frame without a move in the file, and
// that one to the length stops before another stream.
func TestSeekOn(t *testing.T) {
	t.Parallel()

	first, second := fixedStream(42, 2, 20, seekBlock), fixedStream(43, 2, 20, seekBlock)
	file := &brittleFile{Reader: bytes.NewReader(append(first.from(0), second.from(0)...)), reads: 99, seeks: 99}

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 5*seekBlock))

	file.seeks = 0

	require.NoError(t, decoder.Seek(t.Context(), 8*seekBlock-1))

	_, samples, err := decodeGroups(decoder, 1)
	require.NoError(t, err)
	assert.Equal(t, first.samples[2*(8*seekBlock-1):2*8*seekBlock], samples)

	file.seeks = 99

	require.NoError(t, decoder.Seek(t.Context(), 20*seekBlock-1))
	require.NoError(t, decoder.Seek(t.Context(), 20*seekBlock))

	_, samples, err = decodeGroups(decoder, 1)
	require.NoError(t, err)
	assert.Equal(t, second.samples[:2], samples)
}

// TestSeekWrongNumbers checks that seeks end in a file whose numbers do not go up.
func TestSeekWrongNumbers(t *testing.T) {
	t.Parallel()

	for name, number := range map[string]func(at uint64) uint64{
		"every number the same": func(uint64) uint64 { return 0 },
		"going down":            func(at uint64) uint64 { return seekFrames - at },
		"in no order":           func(at uint64) uint64 { return at * 7919 % seekFrames },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := make([]byte, 0, 2*2*seekFrames*(seekBlock+10))
			for at := range uint64(seekFrames) {
				file = append(file, noise(at, 2, seekBlock, 16).frame(number(at))...)
			}

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, _ := decoder.Len()

			for sample := int64(0); sample <= length; sample += 1 + length/50 {
				require.NoError(t, decoder.Seek(t.Context(), sample))

				_, err = decoder.Read(make([]int32, 1000))
				require.True(t, err == nil || err == io.EOF, "%v", err) //nolint:errorlint // Read gives it unwrapped.
			}
		})
	}
}
