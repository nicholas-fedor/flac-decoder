// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// requireSeek seeks, and checks the index and the samples that come next.
//
// Parameters:
//   - walker: the walker.
//   - sample: the index of the sample.
//   - want: the samples from there on.
func requireSeek(t *testing.T, walker *Walker, sample int64, want []int32) {
	t.Helper()

	require.NoError(t, seek(t.Context(), walker, sample))
	require.Equal(t, sample, walker.Index())

	got := make([]int32, len(want))

	read, err := walker.Read(got)
	require.NoError(t, err)
	require.Len(t, want, read)
	assert.Equal(t, want, got, "seek to sample %d", sample)
}

// TestFormatChangeInside checks seeks around frames of another format between those of a long stream. The length goes up
// to the last frame of the file, and the numbers of the foreign frames say nothing of the place in the stream. Every seek
// leads to its sample, natively and in Ogg.
func TestFormatChangeInside(t *testing.T) {
	t.Parallel()

	const (
		size   = 80
		frames = 400
		before = 200
	)

	made := flactest.FixedRecording(81, 2, frames, size)
	foreign := flactest.FixedRecording(82, 1, frames, size)
	head := flactest.FixedInfo(size, 0)

	// Each case has the number of the first foreign frame and how many there are.
	for name, tt := range map[string]struct{ number, count int }{
		"a low number":      {3, 1},
		"the next number":   {before, 1},
		"a high number":     {390, 1},
		"a stretch of them": {3, 20},
	} {
		all := slices.Concat(made.Frames[:before], foreign.Frames[tt.number:tt.number+tt.count], made.Frames[before:])

		// The same frames come in each container.
		for form, file := range map[string][]byte{
			"native": slices.Concat(head, slices.Concat(all...)),
			"ogg":    slices.Concat(flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, all...)...),
		} {
			t.Run(name+", "+form, func(t *testing.T) {
				t.Parallel()

				walker, err := startFile(t.Context(), bytes.NewReader(file))
				require.NoError(t, err)
				require.Equal(t, int64(frames*size), walker.Position.Limit.Sample)
				require.NoError(t, readOn(walker, before*size+1, 1))

				// The first of these seeks starts from a foreign frame.
				for _, frame := range []int64{210, 0, 190, 199, 200, 201, 205, 210, 250, 395, 199, 220} {
					sample := frame*size + 7
					requireSeek(t, walker, sample, made.Samples[2*sample:2*(frame+1)*size])
				}

				// The end of the stream is one of its places too.
				require.NoError(t, seek(t.Context(), walker, frames*size))
				assert.Equal(t, int64(frames*size), walker.Index())
				assert.Zero(t, walker.Stats.Silenced)
			})
		}
	}
}

// TestFormatChangeInsideDamage checks a seek past damaged frames with a foreign one of another format after them. The
// silence for them still counts, and the seek goes on after the foreign frame for a later sample.
func TestFormatChangeInsideDamage(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(83, 2, 400, size)

	walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(
		flactest.FixedInfo(size, 0), made.Part(0, 198), flactest.Damaged(made.Frames[198]), flactest.Damaged(made.Frames[199]),
		flactest.Noise(84, 1, size, 16).Frame(3), made.From(200),
	)))
	require.NoError(t, err)

	silence := make([]int32, 2*size)

	// Each case has a frame and its samples. The seeks share the walker, so they run one at a time.
	for frame, want := range map[int64][]int32{
		198: silence, 199: silence, 200: made.Samples[2*200*size : 2*201*size], 203: made.Samples[2*203*size : 2*204*size],
	} {
		requireSeek(t, walker, frame*size, want)
	}
}

// TestFormatChangeInsideKinds checks seeks past foreign frames of two other formats with small blocks. The stream goes on
// counting in its own blocks after them. A short skip from there needs no move in the file.
func TestFormatChangeInsideKinds(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(92, 2, 1000, size)
	file := flactest.NewBrittleFile(slices.Concat(
		flactest.FixedInfo(size, 0), made.Part(0, 200), flactest.FixedRecording(93, 1, 6, 32).From(3),
		flactest.Noise(94, 3, 32, 16).Frame(6), made.From(200),
	))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	requireSeek(t, walker, 205*size, made.Samples[2*205*size:2*206*size])

	file.Seeks = 0

	requireSeek(t, walker, 208*size, made.Samples[2*208*size:2*209*size])
}

// TestFormatChangeInsideMiss checks that a seek stands before a foreign frame of another format when the sample does not
// come after it in the stream. It never leads to another index.
func TestFormatChangeInsideMiss(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(85, 2, 400, size)
	other := flactest.Noise(86, 1, size, 16).Frame(3)

	// Each case has what comes between frame 199 and frame 399.
	for name, between := range map[string][]byte{
		"a foreign part with higher numbers": slices.Concat(other, made.Part(300, 311), made.Part(200, 399)),
		"a repeat":                           slices.Concat(other, made.Part(150, 160)),
		"nothing of the stream":              other,
		"a cut frame of the stream":          slices.Concat(other, made.Frames[250][:len(made.Frames[250])/2]),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(
				flactest.FixedInfo(size, 0), made.Part(0, 200), between, made.From(399),
			)))
			require.NoError(t, err)

			stats := walker.Stats

			require.NoError(t, seek(t.Context(), walker, 200*size+9))
			assert.Equal(t, int64(200*size), walker.Index())
			assert.Equal(t, stats, walker.Stats)

			_, err = walker.Read(make([]int32, 2))
			require.Equal(t, ErrFormatChanged, err)
			assert.Equal(t, 1, walker.Info().Channels)
		})
	}
}

// TestFormatChangeInsideBare checks a seek past foreign frames that leave their sample rate to a STREAMINFO of their
// own. With that of the stream, they would look like the frames that the seek is after.
func TestFormatChangeInsideBare(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(87, 1, 400, size), bareFrames(12000, 208, 16)

	walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(
		flactest.VariableInfo(44100, 1, 16), made.Part(0, 200),
		flactest.VariableInfo(48000, 1, 16), foreign.From(198), made.From(200),
	)))
	require.NoError(t, err)

	// From here, the seek walks to its sample.
	require.NoError(t, readOn(walker, 200*size-1, 0))
	requireSeek(t, walker, 201*size, made.Samples[201*size:202*size])
}

// TestFormatChangeInsideFailure checks that a read error on the way past a foreign frame leaves the walker as it was.
func TestFormatChangeInsideFailure(t *testing.T) {
	t.Parallel()

	const size = 4000

	made := flactest.FixedRecording(90, 2, 60, size)
	file := flactest.NewBrittleFile(slices.Concat(
		flactest.FixedInfo(size, 0), made.Part(0, 30), flactest.Noise(91, 1, size, 16).Frame(3), made.From(30),
	))

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	reads := 0

	for ; ; reads++ {
		file.Reads = reads

		err = seek(t.Context(), walker, 33*size)
		file.Reads = math.MaxInt

		if err == nil {
			break
		}

		require.ErrorIs(t, err, flactest.ErrBroken)
		assert.Zero(t, walker.Index())
	}

	assert.Greater(t, reads, 1)
	assert.Equal(t, int64(33*size), walker.Index())

	samples, err := flactest.ReadAll(walker.Read, 100)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.Samples[2*33*size:], samples)
}
