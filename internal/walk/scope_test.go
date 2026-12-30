// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"context"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestEnter checks that a search keeps to the scope that the walker has entered, and that it goes back to the start of
// the one before when it leaves.
func TestEnter(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(137, 2, 40, size)

	walker, err := startFile(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)

	before := walker.Position
	within := before.Within(place(made, 10, size), place(made, 20, size), before.Step)

	require.NoError(t, walker.Enter(t.Context(), within, 15*size))
	assert.LessOrEqual(t, walker.Index(), int64(15*size))

	for number, want := range map[int]bool{15: true, 20: false} {
		found, err := walker.Reach(t.Context(), int64(number*size))
		require.NoError(t, err)
		assert.Equal(t, want, found, "frame %d", number)

		if want {
			assert.Equal(t, place(made, number, size), walker.Here())
			assert.Equal(t, int64(len(made.Frames[number])), walker.size)
		}

		require.NoError(t, walker.Enter(t.Context(), within, 15*size))
	}

	walker.Leave(before)
	assert.Equal(t, before.Scope, walker.Position.Scope)
	assert.Equal(t, before.Start.Offset, walker.Current())
	assert.Zero(t, walker.size)

	require.NoError(t, seek(t.Context(), walker, 30*size))

	// The walker has come from the start of the file, where the bytes start to count.
	want := place(made, 30, size)
	want.Stream += before.Start.Stream

	assert.Equal(t, want, walker.Here())
}

// TestReach checks where the walker comes to for a sample, and that it reads only the headers of the frames before it.
// The walker then takes those frames for bytes that it passed over.
func TestReach(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(136, 2, 40, size)

	walker, err := startFile(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)
	require.NoError(t, seek(t.Context(), walker, 30*size))

	own, start := walker.Position.Last, walker.Current()
	require.Equal(t, int64(30), own.Number)

	var found bool

	for sample, want := range map[int64]bool{30 * size: true, 30*size + 1: true, 31*size - 1: true, 40 * size: false} {
		require.NoError(t, seek(t.Context(), walker, 0))

		found, err = walker.Reach(t.Context(), sample)
		require.NoError(t, err)
		assert.Equal(t, want, found, "sample %d", sample)

		if want {
			assert.Equal(t, own, walker.Position.Last)
			assert.True(t, walker.resynced)
		}
	}

	require.NoError(t, seek(t.Context(), walker, 0))

	walker.Position.Limit.Offset = start
	found, err = walker.Reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.False(t, found, "a frame after the limit")

	// A header alone can have any number.
	copy(made.Frames[3], made.Frames[35][:own.Size])

	walker, err = startFile(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)

	found, err = walker.Reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.False(t, found, "a damaged frame before it")

	found, err = walker.Reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.True(t, found, "after that frame")
}

// TestReachFailure checks that a read error on the way to a sample is given, whether it comes in the search for a header
// or in a frame.
func TestReachFailure(t *testing.T) {
	t.Parallel()

	const size = 4000

	made := flactest.FixedRecording(138, 2, 20, size)

	for reads := 0; ; reads++ {
		file := flactest.NewBrittleFile(made.From(0))

		walker, err := startFile(t.Context(), file)
		require.NoError(t, err)

		file.Reads = reads

		found, err := walker.Reach(t.Context(), 12*size)
		if err == nil {
			assert.True(t, found)
			assert.Greater(t, reads, 2)

			break
		}

		require.ErrorIs(t, err, flactest.ErrBroken)
		assert.False(t, found)
	}
}

// TestSeekFailure checks that a seek that fails leaves the walker where it was, within a frame, in
// silence, between two frames and at the end.
func TestSeekFailure(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(44, 2, seekFrames, seekBlock)
	made.Frames[20] = flactest.Damaged(made.Frames[20])

	want := slices.Clone(made.Samples)
	clear(want[2*20*500 : 2*21*500])

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	file := flactest.NewBrittleFile(made.From(0))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	for _, stand := range []int64{0, 7, 499, 500, 20*500 + 9, 299 * 500, 300 * 500} {
		// Each seek fails in another way. The seeks share the walker, so they run one at a time.
		for name, fail := range map[string]func() error{
			"canceled": func() error { return seek(canceled, walker, 100000) },
			"read": func() error {
				file.Reads = 0

				return seek(t.Context(), walker, 100000)
			},
			"seek": func() error {
				file.Seeks = 0

				return seek(t.Context(), walker, 100000)
			},
		} {
			require.NoError(t, seek(t.Context(), walker, stand))

			err = fail()
			require.Error(t, err)

			if name == "canceled" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, flactest.ErrBroken)
			}

			assert.Equal(t, stand, walker.Index(), name)

			file.Reads, file.Seeks = math.MaxInt, math.MaxInt

			got := make([]int32, 2*1100)
			read, err := walker.Read(got)

			if stand == 300*500 {
				require.Equal(t, io.EOF, err)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, want[2*stand:min(2*(stand+1100), int64(len(want)))], got[:read], "%s at %d", name, stand)
		}
	}
}

// TestSeekFailureInSilence checks that a walker goes on after a seek that fails as if there had been
// none, when it stands in silence that the next whole frame alone does not explain.
func TestSeekFailureInSilence(t *testing.T) {
	t.Parallel()

	const stand = 90

	made, short := flactest.FixedRecording(46, 2, 3, 80), flactest.Noise(47, 2, 16, 16)
	first, second := made.Frames[0], flactest.Damaged(made.Frames[1])
	header := short.Header(2080)
	header.Variable = true

	// Each case has the frames of the file, and how their stream ends.
	for name, tt := range map[string]struct {
		frames []byte
		want   error
	}{
		"missing frame":                      {slices.Concat(first, made.Frames[2]), io.EOF},
		"damaged end":                        {slices.Concat(first, second), io.EOF},
		"damaged frame before other formats": {slices.Concat(first, second, flactest.Noise(48, 1, 80, 16).Frame(2)), ErrFormatChanged},
		"long gap before a short block":      {slices.Concat(first, header.Frame(short.Subframes())), io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			var stats [2]Stats

			for failures := range stats {
				walker, err := startFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, 0), tt.frames...)))
				require.NoError(t, err)
				require.NoError(t, seek(t.Context(), walker, stand))

				for range failures {
					require.ErrorIs(t, seek(canceled, walker, 0), context.Canceled)
				}

				length := walker.Position.Limit.Sample
				got, err := flactest.ReadAll(walker.Read, 64)
				require.Equal(t, tt.want, err)
				assert.Len(t, got, int(2*(length-stand)))

				stats[failures] = walker.Stats
			}

			assert.Equal(t, stats[0], stats[1])
		})
	}
}

// TestSeekFailures checks that a second seek that fails does not lose the place that the first one kept,
// however far the first one came.
func TestSeekFailures(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(45, 2, seekFrames, seekBlock)

	for reads := 0; ; reads++ {
		file := flactest.NewBrittleFile(made.From(0))

		walker, err := startFile(t.Context(), file)
		require.NoError(t, err)
		require.NoError(t, seek(t.Context(), walker, 7))

		file.Reads = reads

		err = seek(t.Context(), walker, 100000)
		if err == nil {
			assert.Greater(t, reads, 1)

			break
		}

		require.ErrorIs(t, seek(t.Context(), walker, 100000), flactest.ErrBroken)

		file.Reads = math.MaxInt
		got := make([]int32, 2*1100)

		_, err = walker.Read(got)
		require.NoError(t, err)
		assert.Equal(t, made.Samples[2*7:2*1107], got, "%d reads", reads)
	}
}

// TestOggErrors checks that reading goes on after a file has failed at any point of a seek.
func TestOggErrors(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(204, 2, 20, 100)
	pages := slices.Concat(flactest.OggStream{Segments: 5, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(100, 0), made.Frames...)...)
	target := int64(1505)

	for limit := range 40 {
		for _, seeks := range []bool{false, true} {
			file := flactest.NewBrittleFile(pages)

			walker, err := startFile(t.Context(), file)
			require.NoError(t, err)

			if seeks {
				file.Seeks = limit
			} else {
				file.Reads = limit
			}

			err = seek(t.Context(), walker, target)
			if err != nil {
				require.ErrorIs(t, err, flactest.ErrBroken)
				assert.Zero(t, walker.Index())
			}

			file.Reads, file.Seeks = math.MaxInt, math.MaxInt

			from := walker.Index()

			assert.Equal(t, made.Samples[2*from:], play(walker).samples)
		}
	}
}

// TestSeekKeepsResync checks that a seek that fails between two frames does not hide that bytes were passed over to
// find the second one.
func TestSeekKeepsResync(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(210, 2, 2, 100)
	// The first read ends where the second frame starts.
	junk := make([]byte, flactest.ReadSize-len(made.Frames[0]))
	file := flactest.NewBrittleFile(slices.Concat(made.Frames[0], junk, made.Frames[1]))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	group := make([]int32, 2*100)

	_, err = walker.Read(group)
	require.NoError(t, err)

	file.Reads = 0

	_, err = walker.Read(group)
	require.ErrorIs(t, err, flactest.ErrBroken)
	require.ErrorIs(t, seek(t.Context(), walker, 50), flactest.ErrBroken)

	file.Reads = math.MaxInt

	_, err = walker.Read(group)
	require.NoError(t, err)
	assert.Equal(t, made.Samples[2*100:], group)
	assert.Equal(t, 1, int(walker.Stats.Resyncs))
}
