// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestPassForeign checks where the way past foreign frames leads. It ends at the sample, or before the first foreign
// frames that the stream does not clearly go on after.
func TestPassForeign(t *testing.T) {
	t.Parallel()

	const size = 80

	made, stereo := flactest.FixedRecording(95, 1, 400, size), flactest.FixedRecording(96, 2, 400, size)
	stray := flactest.Noise(97, 3, size, 16)
	ahead := slices.Concat(
		stray.Frame(3), made.Part(200, 210), flactest.FixedRecording(98, 1, 400, size).Part(240, 246), made.From(210),
	)
	short := slices.Concat(stray.Frame(3), flactest.FixedRecording(99, 1, 400, 32).Part(200, 211), made.From(200))
	rate := slices.Concat(flactest.VariableInfo(48000, 1, 16), bareFrames(12500, 208, 16).From(200))

	// Each case has what follows frame 199, the frame to go to and where the walker stands when it does not get there.
	for name, tt := range map[string]struct {
		rest       []byte
		to, stands int64
	}{
		"right after them":              {slices.Concat(stray.Frame(3), made.From(200)), 200, 0},
		"damaged frames after them":     {slices.Concat(stray.Frame(3), flactest.Damaged(made.Part(200, 204)), made.From(204)), 205, 0},
		"numbers that run on":           {slices.Concat(stereo.Part(200, 220), made.From(220)), 225, 0},
		"numbers that jump, then go on": {slices.Concat(stray.Frame(300), made.From(301)), 305, 200},
		"a jump":                        {slices.Concat(stray.Frame(3), made.From(300)), 305, 200},
		"a damaged foreign frame":       {slices.Concat(stray.Frame(3), flactest.Damaged(stray.Frame(4)), made.From(201)), 200, 200},
		"silence before a later jump":   {ahead, 215, 200},
		"a frame after a later jump":    {ahead, 240, 200},
		"blocks of another size":        {short, 201, 200},
		"a second kind with metadata":   {slices.Concat(stray.Frame(300), rate, made.From(200)), 201, 0},
		"a second part that ends it": {
			slices.Concat(stray.Frame(3), made.Part(200, 210), stray.Frame(4), made.Part(150, 160), made.From(399)), 215, 210,
		},
	} {
		// A jump in the numbers before the foreign frames says nothing about what comes after them.
		for _, broken := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, broken before %t", name, broken), func(t *testing.T) {
				t.Parallel()

				file := slices.Concat(flactest.VariableInfo(44100, 1, 16), made.Part(0, 200), tt.rest)

				walker, err := startFile(t.Context(), bytes.NewReader(file))
				require.NoError(t, err)

				// The search for the end can miss any of these frames in a longer stream.
				walker.Position.Limit = timeline.Place{Offset: int64(len(file)), Sample: 400 * size, Stream: 0}

				require.NoError(t, walker.advance(t.Context(), 200*size))
				require.True(t, walker.foreign())

				walker.Position.Broken = broken

				require.NoError(t, walker.passForeign(t.Context(), tt.to*size, walker.Stats))
				assert.Equal(t, broken, walker.Position.Broken)
				assert.Equal(t, Info{SampleRate: 44100, Channels: 1, BitDepth: 16}, walker.Info())

				got := make([]int32, size)
				index := walker.Index()
				_, err = walker.Read(got)

				if tt.stands > 0 {
					assert.Equal(t, tt.stands*size, index)
					require.Equal(t, ErrFormatChanged, err)

					return
				}

				require.NoError(t, err)
				assert.Equal(t, tt.to*size, index)
				assert.Equal(t, made.Samples[tt.to*size:(tt.to+1)*size], got)
			})
		}
	}
}

// TestPassForeignDoubt checks the way past two parts of foreign frames with nothing of the stream between them. The
// second one is a frame that has the format of the stream only by the STREAMINFO of the first one.
func TestPassForeignDoubt(t *testing.T) {
	t.Parallel()

	const size = 80

	// The numbers count samples, as the headers and STREAMINFO say.
	frame := func(number uint64) (flactest.Samples, flactest.Header) {
		samples := flactest.Noise(number, 1, size, 16)
		header := samples.Header(number * size)
		header.Variable = true

		return samples, header
	}

	made := new(flactest.Recording)
	for number := range uint64(400) {
		made.Add(frame(number))
	}

	samples, bare := frame(200)
	bare.SampleRate = 0

	first := slices.Concat(
		flactest.VariableInfo(48000, 1, 16), made.Part(0, 200),
		flactest.VariableInfo(44100, 2, 16), flactest.Noise(1, 2, size, 16).Frame(3),
	)
	second := slices.Concat(first, bare.Frame(samples.Subframes()))

	// Each case has the frame that the stream goes on with and where the walker then stands. Only the offset tells the
	// foreign frame 200 from that of the stream.
	for name, tt := range map[string]struct{ from, stands int }{
		"no frame missing": {200, len(second)},
		"a frame missing":  {201, len(first)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(second, made.From(tt.from))

			walker, err := startFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			walker.Position.Limit = timeline.Place{Offset: int64(len(file)), Sample: 400 * size, Stream: 0}

			require.NoError(t, walker.advance(t.Context(), 200*size))
			require.True(t, walker.foreign())
			require.NoError(t, walker.passForeign(t.Context(), 200*size, walker.Stats))
			assert.Equal(t, int64(200*size), walker.Index())
			assert.Equal(t, int64(tt.stands), walker.Current())
			assert.Equal(t, tt.stands == len(first), walker.foreign())
		})
	}
}

// TestPassForeignLimit checks that the way through a long part ends before the part does, whether it holds foreign frames
// or no frame at all. The walker reads little more than 16 MiB of it.
func TestPassForeignLimit(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(98, 2, 400, size)
	long := flactest.Noise(99, 8, 65535, 24)

	frames := make([][]byte, 0, 16)
	for number := range uint64(16) {
		frames = append(frames, long.Frame(number))
	}

	// part lies between the two halves of the stream.
	for name, part := range map[string][]byte{
		"foreign frames": slices.Concat(frames...),
		"no frame":       slices.Concat(flactest.Noise(100, 1, size, 16).Frame(3), make([]byte, 40<<20)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(flactest.FixedInfo(size, 0), made.Part(0, 200), part, made.From(200))
			file := flactest.NewBrittleFile(data)

			walker, err := startFile(t.Context(), file)
			require.NoError(t, err)

			walker.Position.Limit = timeline.Place{Offset: int64(len(data)), Sample: 400 * size, Stream: 0}

			require.NoError(t, walker.advance(t.Context(), 200*size))
			require.True(t, walker.foreign())

			file.Reads = math.MaxInt

			require.NoError(t, walker.passForeign(t.Context(), 203*size, walker.Stats))
			assert.Equal(t, int64(200*size), walker.Index())
			assert.Less(t, math.MaxInt-file.Reads, 20<<20/flactest.ReadSize)
		})
	}
}

// TestPassForeignWork checks that long silent frames of a few bytes do not make a seek decode without end. All parts on
// the way count together.
func TestPassForeignWork(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(102, 2, 400, size)
	// The numbers do not go up, so each of these frames is decoded twice.
	silent := bytes.Repeat(flactest.Silence(8, 65535).ConstantFrame(3), 150)

	// Each case has what follows frame 199 and where the walker stands on the way to frame 215.
	for name, tt := range map[string]struct {
		rest   []byte
		stands int64
	}{
		"one part":        {slices.Concat(silent, made.From(200)), 215},
		"a long part":     {slices.Concat(silent, silent, made.From(200)), 200},
		"two short parts": {slices.Concat(silent, made.Part(200, 210), silent, made.From(210)), 210},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(flactest.FixedInfo(size, 0), made.Part(0, 200), tt.rest)

			walker, err := startFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			walker.Position.Limit = timeline.Place{Offset: int64(len(file)), Sample: 400 * size, Stream: 0}

			require.NoError(t, walker.advance(t.Context(), 200*size))
			require.True(t, walker.foreign())
			require.NoError(t, walker.passForeign(t.Context(), 215*size, walker.Stats))
			assert.Equal(t, tt.stands*size, walker.Index())
		})
	}
}

// TestPassForeignDamage checks that frames which fail count toward the limit of the work while the search goes from one to
// the next.
func TestPassForeignDamage(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(107, 2, 400, size)
	start := flactest.LongStart(3)
	data := slices.Concat(
		flactest.FixedInfo(size, 0), made.Part(0, 200), flactest.Noise(108, 1, size, 16).Frame(3),
		bytes.Repeat(start, 15<<20/len(start)), made.From(200),
	)

	walker, err := startFile(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	walker.Position.Limit = timeline.Place{Offset: int64(len(data)), Sample: 400 * size, Stream: 0}

	require.NoError(t, walker.advance(t.Context(), 200*size))
	require.True(t, walker.foreign())

	done := walker.Source.Work.Done

	require.NoError(t, walker.passForeign(t.Context(), 215*size, walker.Stats))
	assert.Equal(t, int64(200*size), walker.Index())
	assert.Less(t, walker.Source.Work.Done-done, int64(maxForeignWork+1<<20))
}

// TestPassForeignMany checks a seek past many short parts right after each other. It gets past some, but it does not search
// the file again for each of thousands.
func TestPassForeignMany(t *testing.T) {
	t.Parallel()

	const size = 80

	made, stray := flactest.FixedRecording(105, 2, 800, size), flactest.Noise(106, 1, size, 16).Frame(3)

	// Each case has the number of parts and the frame where the walker then stands on the way to frame 750.
	for name, tt := range map[string]struct {
		parts  int
		stands int64
	}{
		"some": {100, 750},
		"more": {500, 328},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(flactest.FixedInfo(size, 0), made.Part(0, 200))
			for number := range tt.parts {
				data = slices.Concat(data, stray, made.Frames[200+number])
			}

			data = slices.Concat(data, made.From(200+tt.parts))

			walker, err := startFile(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)

			// A search looks this far ahead of the sample, so each one ends where it starts.
			walker.largest = int64(len(data))
			walker.Position.Limit = timeline.Place{Offset: int64(len(data)), Sample: 800 * size, Stream: 0}

			require.NoError(t, walker.advance(t.Context(), 200*size))
			require.True(t, walker.foreign())
			require.NoError(t, walker.passForeign(t.Context(), 750*size, walker.Stats))
			assert.Equal(t, tt.stands*size, walker.Index())
		})
	}
}

// TestPassForeignFar checks that the way to a sample far after foreign frames leaves out most of the frames in between.
func TestPassForeignFar(t *testing.T) {
	t.Parallel()

	const size = 4000

	made := flactest.FixedRecording(103, 1, 600, size)
	data := slices.Concat(
		flactest.VariableInfo(44100, 1, 16), made.Part(0, 100), flactest.Noise(104, 3, size, 16).Frame(3), made.From(100),
	)
	file := flactest.NewBrittleFile(data)

	walker, err := startFile(t.Context(), file)
	require.NoError(t, err)

	walker.Position.Limit = timeline.Place{Offset: int64(len(data)), Sample: 600 * size, Stream: 0}

	require.NoError(t, walker.advance(t.Context(), 100*size))
	require.True(t, walker.foreign())

	file.Reads = math.MaxInt

	require.NoError(t, walker.passForeign(t.Context(), 550*size, walker.Stats))
	assert.Less(t, math.MaxInt-file.Reads, 30)
	assert.Equal(t, int64(550*size), walker.Index())

	got := make([]int32, size)
	_, err = walker.Read(got)
	require.NoError(t, err)
	assert.Equal(t, made.Samples[550*size:551*size], got)
}

// TestPassForeignBeyond checks a seek to a sample that the stream lacks between two parts of foreign frames. The second
// part has the format of the stream only by the STREAMINFO of the first one. The walker stays before the first part.
func TestPassForeignBeyond(t *testing.T) {
	t.Parallel()

	const size = 80

	made, stereo := flactest.FixedRecording(100, 1, 400, size), flactest.FixedRecording(101, 2, 4, size)

	// The frames say 44,100 Hz themselves, unlike the STREAMINFO of the stream.
	file := slices.Concat(
		flactest.VariableInfo(48000, 1, 16), made.Part(0, 200),
		flactest.VariableInfo(44100, 2, 16), stereo.From(3),
		bareFrames(12800, 202, 16).From(201), made.From(202),
	)

	walker, err := startFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// The search for the end can miss any of these frames in a longer stream.
	walker.Position.Limit = timeline.Place{Offset: int64(len(file)), Sample: 400 * size, Stream: 0}

	require.NoError(t, walker.advance(t.Context(), 200*size))
	require.True(t, walker.foreign())
	require.NoError(t, walker.passForeign(t.Context(), 200*size, walker.Stats))
	assert.Equal(t, int64(200*size), walker.Index())
	assert.True(t, walker.foreign())
}
