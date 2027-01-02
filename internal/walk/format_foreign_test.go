// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestForeignStart checks that the metadata of another stream changes nothing for frames that leave their bit depth to
// STREAMINFO, whether it lies between two of them or has replaced some.
func TestForeignStart(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.BareRecording(87, 9, size)

	// Each case has the first frame after the metadata and the number of frames that it has replaced.
	for name, tt := range map[string]struct{ after, lost int }{
		"between two frames":   {3, 0},
		"in the place of some": {5, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := startStream(t.Context(), bytes.NewReader(slices.Concat(
				flactest.VariableInfo(44100, 2, 15), made.Part(0, 3), flactest.FixedInfo(size, 0), made.From(tt.after),
			)))
			require.NoError(t, err)

			want := slices.Clone(made.Samples)

			clear(want[2*3*size : 2*tt.after*size])

			runs, err := playRuns(walker)
			require.Equal(t, io.EOF, err)
			require.Len(t, runs, 1)
			assert.Equal(t, want, runs[0].samples)
			assert.Equal(t, int64(tt.lost*size), walker.Stats.Silenced)
		})
	}
}

// TestForeignFormat checks that the stream goes on where it was after a foreign frame of another format, whatever number
// and size that frame has. The length in STREAMINFO still shows the cut, also after a seek back.
func TestForeignFormat(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(99, 2, 300, size)

	// Each case has the number of the foreign frame. The last one is also that of the frame before it.
	for name, number := range map[string]uint64{"a low number": 3, "the same number": 199} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(
				flactest.FixedInfo(size, 400*size),
				made.Part(0, 200), flactest.Noise(100, 1, 32, 16).Frame(number), made.From(200),
			)

			for _, walker := range startBoth(t, file) {
				runs, err := playRuns(walker)
				require.Equal(t, io.ErrUnexpectedEOF, err)
				require.Len(t, runs, 3)
				assert.Equal(t, int64(200*size), runs[2].start)
				assert.Equal(t, made.Samples[2*200*size:], runs[2].samples)

				if walker.Source.Seekable() {
					require.NoError(t, seek(t.Context(), walker, 250*size))

					_, err = playRuns(walker)
					assert.Equal(t, io.ErrUnexpectedEOF, err)
				}
			}

			// The seek comes while the foreign frame is the last one.
			walker, err := startFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)
			require.NoError(t, readOn(walker, 200*size+1, 1))
			require.NoError(t, seek(t.Context(), walker, 250*size))

			_, err = playRuns(walker)
			assert.Equal(t, io.ErrUnexpectedEOF, err)
		})
	}
}

// TestForeignFormatEarly checks that a foreign frame of another format right after the first frame does not change what
// the numbers of the stream count, whatever number it has.
func TestForeignFormatEarly(t *testing.T) {
	t.Parallel()

	const size = 80

	samples, frames := flactest.VariableRecording(false), flactest.FixedRecording(105, 2, 20, size)

	// Its block sizes suggest that the numbers count samples.
	fields := flactest.StreamInfo{
		Samples: 50 * size, SampleRate: 44100, MinBlockSize: 16, MaxBlockSize: size, Channels: 1, BitDepth: 15,
	}
	misleading := flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Body: fields.Bytes()})

	// Each case has the start of the stream, its frames, the number of the foreign frame and how the stream then ends.
	for name, tt := range map[string]struct {
		start  []byte
		made   *flactest.Recording
		number uint64
		want   error
	}{
		"sample numbers":                     {flactest.VariableInfo(44100, 2, 16), samples, 3, io.EOF},
		"sample numbers, the next frame":     {flactest.VariableInfo(44100, 2, 16), samples, 1, io.EOF},
		"sample numbers, the next sample":    {flactest.VariableInfo(44100, 2, 16), samples, 100, io.EOF},
		"frame numbers, a wrong guess":       {misleading, frames, 3, io.ErrUnexpectedEOF},
		"frame numbers, the next frame":      {flactest.FixedInfo(size, 50*size), frames, 1, io.ErrUnexpectedEOF},
		"frame numbers, the size of a block": {flactest.FixedInfo(size, 50*size), frames, size, io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			foreign := flactest.Noise(104, 1, 32, 16).Frame(tt.number)

			for _, walker := range startBoth(t, slices.Concat(tt.start, tt.made.Part(0, 1), foreign, tt.made.From(1))) {
				runs, err := playRuns(walker)
				require.Equal(t, tt.want, err)
				require.Len(t, runs, 3)
				assert.Equal(t, int64(len(runs[0].samples)/2), runs[2].start)
				assert.Equal(t, tt.made.Samples, slices.Concat(runs[0].samples, runs[2].samples))
				assert.Zero(t, walker.Stats.Silenced)
			}
		})
	}
}

// TestForeignFormatNumbering checks that a stream of a single frame keeps its block size for its numbers when a stream of
// another format and a long one of the same format with smaller blocks follow.
func TestForeignFormatNumbering(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(106, 2, 6, size), flactest.FixedRecording(107, 1, 5, size)
	third := flactest.FixedRecording(108, 2, 200, 40)
	_, start := declare(1, 5*size)

	// Each case has the metadata of the second stream.
	for name, start := range map[string][]byte{"metadata": start, "no metadata": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(
				flactest.FixedInfo(size, 0), first.From(5), start, second.From(0), flactest.FixedInfo(40, 0), third.From(0),
			)) {
				runs, err := playRuns(walker)
				require.Equal(t, io.EOF, err)
				require.Len(t, runs, 3)
				assert.Equal(t, int64(5*size), runs[0].start)
			}
		})
	}
}
