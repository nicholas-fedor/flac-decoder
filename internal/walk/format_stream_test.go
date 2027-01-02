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

// TestFormatChangeLoss checks that damage right at a change of format counts, although it gives no silence.
func TestFormatChangeLoss(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(83, 2, 6, size), flactest.FixedRecording(84, 1, 6, size)

	for _, walker := range startBoth(t, slices.Concat(first.From(0), flactest.Damaged(second.Frames[0]), second.From(1))) {
		runs, err := playRuns(walker)
		require.Equal(t, io.EOF, err)
		require.Len(t, runs, 2)
		assert.Equal(t, second.Samples[size:], runs[1].samples)
		assert.Equal(t, Stats{Frames: 11, Resyncs: 1, Silenced: 0}, walker.Stats)
	}
}

// TestFormatChangeCut checks that the length in STREAMINFO still shows a cut after a change of format inside the stream,
// also when the first frame of the new format is damaged.
func TestFormatChangeCut(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(85, 2, 10, size), flactest.FixedRecording(86, 1, 50, size)

	for _, walker := range startBoth(t, slices.Concat(
		flactest.FixedInfo(size, 100*size), first.From(0), flactest.Damaged(second.Frames[10]), second.From(11),
	)) {
		runs, err := playRuns(walker)
		require.Equal(t, io.ErrUnexpectedEOF, err)
		require.Len(t, runs, 2)
		assert.Equal(t, int64(11*size), runs[1].start)
	}
}

// TestFormatChangeLength checks that the length of the first stream says nothing of the next one. A damaged last frame
// that starts at that length gives silence.
func TestFormatChangeLength(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(88, 2, 5, size), flactest.FixedRecording(89, 1, 6, size)
	_, start := declare(1, 6*size)

	// start is the metadata of the second stream.
	for name, start := range map[string][]byte{"metadata": start, "no metadata": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(
				flactest.FixedInfo(size, 5*size), first.From(0), start, second.Part(0, 5), flactest.Damaged(second.Frames[5]),
			)) {
				runs, err := playRuns(walker)
				require.Equal(t, io.EOF, err)
				require.Len(t, runs, 2)
				assert.Len(t, runs[1].samples, 6*size)
				assert.Equal(t, int64(size), walker.Stats.Silenced)

				require.NoError(t, seek(t.Context(), walker, 0))
				assert.Equal(t, int64(5*size), walker.Position.Total)
			}
		})
	}
}

// bareFrames returns mono frames that leave their sample rate and bit depth to STREAMINFO.
//
// Parameters:
//   - seed: the seed of the noise.
//   - frames: the number of frames.
//   - bitDepth: the number of bits in a sample.
//
// Returns:
//   - *flactest.Recording: the recording, with 80 samples in each frame.
func bareFrames(seed, frames uint64, bitDepth int) *flactest.Recording {
	made := new(flactest.Recording)

	for number := range frames {
		samples := flactest.Noise(seed+number, 1, 80, bitDepth)
		header := samples.Header(number)
		header.SampleRate, header.BitDepth = 0, 0

		made.Add(samples, header)
	}

	return made
}

// TestFormatChangeKeepsLength checks that metadata between two frames whose numbers go on leaves the length of the
// stream alone, although the format changes there.
func TestFormatChangeKeepsLength(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(94, 2, 10, size), flactest.FixedRecording(95, 1, 50, size)
	_, longer := declare(1, 900*size)

	// Each case has the metadata, the length of the stream in frames and how the stream then ends.
	for name, tt := range map[string]struct {
		start  []byte
		length uint64
		want   error
	}{
		"a cut stream":   {flactest.FixedInfo(size, 0), 100, io.ErrUnexpectedEOF},
		"a whole stream": {longer, 50, io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(
				flactest.FixedInfo(size, tt.length*size), first.From(0), tt.start, second.From(10),
			)) {
				_, err := playRuns(walker)
				assert.Equal(t, tt.want, err)
			}
		})
	}
}

// TestFormatChangeEarly checks a stream whose format changes right after its first frame, while STREAMINFO suggests that
// the numbers count samples. The two frames show that they count frames, so the length still shows the cut.
func TestFormatChangeEarly(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(102, 2, 1, size), flactest.FixedRecording(103, 1, 10, size)
	_, start := declare(1, 9*size)

	fields := flactest.StreamInfo{
		Samples: 100 * size, SampleRate: 44100, MinBlockSize: 16, MaxBlockSize: size, Channels: 1, BitDepth: 15,
	}
	info := flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Body: fields.Bytes()})

	// Each case has the metadata between the two formats.
	for name, start := range map[string][]byte{"no metadata": nil, "metadata": start} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(info, first.From(0), start, second.From(1))) {
				runs, err := playRuns(walker)
				require.Equal(t, io.ErrUnexpectedEOF, err)
				require.Len(t, runs, 2)
				assert.Equal(t, int64(size), runs[1].start)
				assert.Equal(t, runs[0].declared, runs[1].declared)
			}
		})
	}
}

// TestFormatChangeNoInfo checks that the STREAMINFO of a stream says nothing of a later one that has none.
func TestFormatChangeNoInfo(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second, third := flactest.FixedRecording(96, 2, 7, size), flactest.FixedRecording(97, 1, 5, size), flactest.FixedRecording(98, 3, 6, size)
	_, start := declare(1, 5*size)

	for _, walker := range startBoth(t, slices.Concat(
		flactest.FixedInfo(size, 0), first.From(0), start, second.From(0), third.Part(0, 5), flactest.Damaged(third.Frames[5]),
	)) {
		runs, err := playRuns(walker)
		require.Equal(t, io.EOF, err)
		require.Len(t, runs, 3)
		assert.Len(t, runs[2].samples, 3*6*size)
		assert.Equal(t, int64(size), walker.Stats.Silenced)
	}
}

// TestBareFormat checks that frames which leave their format to STREAMINFO keep that of their own stream. Frames of
// another format that give it themselves come between them.
func TestBareFormat(t *testing.T) {
	t.Parallel()

	const size = 80

	made := bareFrames(10100, 20, 24)
	head := flactest.VariableInfo(44100, 1, 24)
	usual := Info{SampleRate: 44100, Channels: 1, BitDepth: 24}

	// Each case has the number of the frame between them, and that of the frame after it.
	for name, tt := range map[string]struct {
		number uint64
		after  int
	}{
		"a foreign frame":           {3, 10},
		"a frame of the stream":     {10, 11},
		"a foreign frame far ahead": {5000, 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			other := flactest.Noise(102, 1, size, 16)

			for _, walker := range startBoth(t, slices.Concat(head, made.Part(0, 10), other.Frame(tt.number), made.From(tt.after))) {
				runs, err := playRuns(walker)
				require.Equal(t, io.EOF, err)
				require.Len(t, runs, 3)
				assert.Equal(t, other.Interleaved(), runs[1].samples)
				assert.Equal(t, usual, runs[2].info)
				assert.Equal(t, made.Samples[tt.after*size:], runs[2].samples)
				assert.Zero(t, walker.Stats.Silenced)
			}
		})
	}
}

// TestFormatChangeRecovery checks that a seek whose read fails leaves the walker as it was next to a change of format. The
// frames of the second stream leave their format to its STREAMINFO.
func TestFormatChangeRecovery(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(110, 2, 6, size), bareFrames(11200, 5, 24)
	declared, start := declare(1, 5*size)
	data := slices.Concat(flactest.FixedInfo(size, 6*size), first.From(0), start, second.From(0))

	// Each case has the number of samples read before the seek, in groups of every channel, and the number of changes
	// among them. The room of one more read follows. When it is larger than what the first stream has left, the walker has
	// met the change and still has to tell of it.
	for name, tt := range map[string]struct{ groups, changes, room int }{
		"before the change": {6*size - 1, 0, 2},
		"at the change":     {6*size - 1, 0, 4},
		"in the new format": {6 * size, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := flactest.NewBrittleFile(data)

			// play starts a file and reads up to the seek.
			play := func(file io.ReadSeeker) *Walker {
				walker, err := startFile(t.Context(), file)
				require.NoError(t, err)
				require.NoError(t, readOn(walker, tt.groups, tt.changes))

				_, err = walker.Read(make([]int32, tt.room))
				require.NoError(t, err)

				return walker
			}

			walker, other := play(file), play(bytes.NewReader(data))

			file.Reads = 0
			require.ErrorIs(t, seek(t.Context(), walker, 100), flactest.ErrBroken)

			file.Reads = len(data)

			want, err := playRuns(other)
			require.Equal(t, io.EOF, err)

			runs, err := playRuns(walker)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, want, runs)
			assert.Equal(t, declared, runs[len(runs)-1].declared)
			assert.Equal(t, other.Stats, walker.Stats)
		})
	}
}

// TestFormatChangeBack checks that a stream which takes on the format of the one before it stays the same stream, also
// when it lacks a frame there.
func TestFormatChangeBack(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(103, 2, 6, 200), flactest.FixedRecording(104, 1, 20, size)
	third := flactest.FixedRecording(105, 2, 30, size)
	declared, start := declare(1, 0)

	for _, number := range []int{20, 21} {
		for _, walker := range startBoth(t, slices.Concat(
			flactest.FixedInfo(200, 0), first.From(0), start, second.From(0), third.From(number),
		)) {
			runs, err := playRuns(walker)
			require.Equal(t, io.EOF, err)
			require.Len(t, runs, 3)
			assert.Equal(t, int64(number*size), runs[2].start)
			assert.Equal(t, declared, runs[2].declared)
		}
	}
}

// TestBareStart checks that frames whose bit depth nothing gives stay out of the stream in every pass over the file.
func TestBareStart(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(106, 1, 10, size)

	for _, walker := range startBoth(t, slices.Concat(bareFrames(10700, 3, 16).From(0), made.From(0))) {
		runs, err := playRuns(walker)
		require.Equal(t, io.EOF, err)
		require.Len(t, runs, 1)
		assert.Equal(t, made.Samples, runs[0].samples)
	}
}

// TestBareStream checks that a stream whose headers leave out values keeps its own STREAMINFO to its end, whatever the
// streams before it say.
func TestBareStream(t *testing.T) {
	t.Parallel()

	const size = 80

	explicit, between := flactest.FixedRecording(108, 1, 3, size), flactest.FixedRecording(109, 2, 200, size)
	bare, deep := bareFrames(11000, 20, 16), bareFrames(11100, 20, 24)
	head := flactest.VariableInfo(44100, 1, 16)
	_, start := declare(1, 0)

	// Each case has the file, the number of runs, and the samples of the last one.
	for name, tt := range map[string]struct {
		file []byte
		runs int
		want []int32
	}{
		"after one of the same format": {
			slices.Concat(explicit.From(0), head, bare.From(0)), 1, append(slices.Clone(explicit.Samples), bare.Samples...),
		},
		"with the format of the one before the last": {
			slices.Concat(explicit.From(0), between.From(0), head, bare.From(3)), 3, bare.Samples[3*size:],
		},
		"with a gap up to the end of the one before": {
			slices.Concat(flactest.FixedInfo(size, 0), between.Part(0, 6), start, deep.Part(0, 4), deep.From(6)), 2,
			slices.Concat(deep.Samples[:4*size], make([]int32, 2*size), deep.Samples[6*size:]),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, tt.file) {
				for range 2 {
					runs, err := playRuns(walker)
					require.Equal(t, io.EOF, err)
					require.Len(t, runs, tt.runs)
					assert.Equal(t, tt.want, runs[tt.runs-1].samples)

					if !walker.Source.Seekable() {
						break
					}

					require.NoError(t, seek(t.Context(), walker, 0))
				}
			}
		})
	}
}
