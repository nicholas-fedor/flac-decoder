// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestSurveyParts checks the order and the bounds of the parts. Those of the origins that the stream starts and ends with
// come first, then those of the largest of the others. Parts with lower numbers than the first one count only when their
// origin is larger than the first one.
func TestSurveyParts(t *testing.T) {
	t.Parallel()

	// Each case has the stretches of a file and the parts that they give.
	for name, test := range map[string]struct {
		// ranges are the first number of each stretch and the one after its last. The frames have no bytes between them.
		ranges  [][2]int64
		origins []int
		// limit is the number of frames before the end of the stream.
		limit int64
		// want counts the frames before each part and before its end.
		want [][2]int64
	}{
		"one":              {[][2]int64{{0, 50}}, []int{0}, 50, [][2]int64{{0, 50}}},
		"foreign frames":   {[][2]int64{{0, 50}, {90, 95}, {55, 80}}, []int{0, 1, 0}, 80, [][2]int64{{0, 50}, {55, 80}, {50, 55}}},
		"a jump":           {[][2]int64{{0, 50}, {90, 95}}, []int{0, 1}, 55, [][2]int64{{0, 50}, {50, 55}}},
		"foreign in jumps": {[][2]int64{{0, 50}, {60, 70}, {90, 95}, {70, 80}, {99, 100}}, []int{0, 1, 2, 1, 3}, 76, [][2]int64{{0, 50}, {75, 76}, {50, 60}, {65, 75}, {60, 65}}},
		"the larger first": {[][2]int64{{0, 50}, {90, 95}, {60, 70}, {99, 100}}, []int{0, 1, 2, 3}, 66, [][2]int64{{0, 50}, {65, 66}, {55, 65}, {50, 55}}},
		"lower inside":     {[][2]int64{{100, 150}, {10, 20}, {160, 170}}, []int{0, 1, 0}, 70, [][2]int64{{0, 50}, {60, 70}}},
		"lower, and more":  {[][2]int64{{100, 105}, {10, 50}, {110, 115}}, []int{0, 1, 2}, 50, [][2]int64{{0, 5}, {45, 50}, {5, 45}}},
		"foreign after it": {[][2]int64{{0, 50}, {20, 25}, {90, 95}, {30, 35}}, []int{0, 1, 2, 3}, 60, [][2]int64{{0, 50}, {55, 60}, {50, 55}}},
		"after the limit":  {[][2]int64{{0, 50}, {40, 45}}, []int{0, 1}, 50, [][2]int64{{0, 50}}},
		"crowded":          {[][2]int64{{0, 50}, {90, 95}, {50, 80}}, []int{0, 1, 0}, 86, [][2]int64{{0, 50}, {50, 55}, {0, 86}}},
		"crowded later":    {[][2]int64{{0, 50}, {90, 95}, {50, 80}}, []int{0, 1, 0}, 55, [][2]int64{{0, 50}, {50, 55}}},
		"only the last":    {[][2]int64{{0, 50}}, []int{0}, 51, [][2]int64{{0, 51}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf(test.origins, test.ranges...)
			got := make([][2]int64, 0, len(test.want))
			stream := timeline.Scope{Limit: timeline.Place{Offset: test.limit * frameBytes, Sample: 100 * partBlock}, Found: partBlock}

			for _, each := range found.parts(stream) {
				require.Zero(t, each.Low.Offset%frameBytes)

				got = append(got, [2]int64{each.Low.Offset / frameBytes, each.High.Offset / frameBytes})
			}

			assert.Equal(t, test.want, got)
		})
	}

	// The largest origin comes last once some of its frames are known to be foreign.
	found := surveyOf([]int{0, 1, 2, 3}, [2]int64{0, 50}, [2]int64{60, 65}, [2]int64{40, 70}, [2]int64{80, 85})
	assert.Equal(t, []int{0, 3, 2, 1}, found.rank(90*frameBytes, partBlock))

	found.origins[2].foreign = true
	assert.Equal(t, []int{0, 3, 1, 2}, found.rank(90*frameBytes, partBlock))
}

// TestMeasureParts checks that Measure keeps what it has found out about foreign frames, so that no seek has to read the headers
// again.
func TestMeasureParts(t *testing.T) {
	t.Parallel()

	_, audio := strays{600, 300, 10, 900, 80}.parts()

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	want := []int64{0, 310 * partBlock, 900 * partBlock}
	got := make([]int64, 0, len(want))

	for _, each := range walker.Parts {
		got = append(got, each.Low.Sample)
	}

	assert.Equal(t, want, got)
	assert.Equal(t, int64(0), walker.Position.Last.Number, "the walker stands at the start")
}

// TestPartPlaces checks the indexes at both ends of each part, and the last frame before it. The end of the stream comes
// with its own index, and the first part starts with the audio.
func TestPartPlaces(t *testing.T) {
	t.Parallel()

	start, limit := timeline.Place{Offset: -42, Sample: 0}, timeline.Place{Offset: 12500, Sample: 100 * partBlock}
	found := surveyOf([]int{0, 1, 0}, [2]int64{0, 50}, [2]int64{90, 120}, [2]int64{55, 100})

	assert.Equal(t, []timeline.Part{
		{Low: start, High: timeline.Place{Offset: 5000, Sample: 50 * partBlock}, Before: start},
		{
			Low: timeline.Place{Offset: 8000, Sample: 55 * partBlock, Stream: 8000}, High: limit,
			Before: timeline.Place{Offset: 7900, Sample: 119 * partBlock, Stream: 7900},
		},
		{
			Low:    timeline.Place{Offset: 5000, Sample: 90 * partBlock, Stream: 5000},
			High:   timeline.Place{Offset: 8000, Sample: 120 * partBlock},
			Before: timeline.Place{Offset: 4900, Sample: 49 * partBlock, Stream: 4900},
		},
	}, found.parts(timeline.Scope{Start: start, Limit: limit, Found: partBlock}))
}

// TestSeekMidway checks where seeks lead in streams that start midway, and in those with foreign frames before the first
// one of their own. An index below that of the start leads to the start when only foreign frames have it.
func TestSeekMidway(t *testing.T) {
	t.Parallel()

	made, foreign := flactest.FixedRecording(164, 2, 600, partBlock), flactest.FixedRecording(165, 2, 800, partBlock)

	// audio holds the frames of the file.
	for name, test := range map[string]struct {
		audio [][]byte
		// first is the stream that the file starts with.
		first *flactest.Recording
		// want tells which frame a seek to the start of another one leads to.
		want map[int64]int64
	}{
		"lower ones inside": {
			slices.Concat(made.Frames[300:350], foreign.Frames[:10], made.Frames[360:]), made,
			map[int64]int64{0: 300, 5: 300, 299: 300, 300: 300, 349: 349, 360: 360, 599: 599},
		},
		"lower ones soon after the start": {
			slices.Concat(made.Frames[300:304], foreign.Frames[5:15], made.Frames[314:]), made,
			map[int64]int64{0: 300, 5: 300, 14: 300, 303: 303, 314: 314, 599: 599},
		},
		"larger foreign ones between": {
			slices.Concat(made.Frames[:50], made.Frames[200:210], foreign.Frames[40:206], made.Frames[590:]), made,
			map[int64]int64{0: 0, 49: 49, 200: 200, 205: 205, 209: 209, 599: 599},
		},
		"foreign ones first, with numbers of the stream": {
			slices.Concat(foreign.Frames[300:305], made.Frames[5:310], made.Frames[400:]), foreign,
			map[int64]int64{0: 300, 5: 5, 100: 100, 299: 299, 309: 309, 400: 400, 599: 599},
		},
		"foreign ones first": {
			slices.Concat(foreign.Frames[700:705], made.Frames[5:]), foreign,
			map[int64]int64{0: 700, 5: 5, 300: 300, 599: 599},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := append(flactest.FixedInfo(partBlock, 600*partBlock), slices.Concat(test.audio...)...)

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			start := walker.Index()

			for number, want := range test.want {
				from := made
				if want*partBlock == start {
					from = test.first
				}

				got := make([]int32, 2*partBlock)

				require.NoError(t, Find(t.Context(), walker, number*partBlock))
				require.Equal(t, want*partBlock, walker.Index(), "frame %d", number)

				_, err = walker.Read(got)
				require.NoError(t, err)
				assert.Equal(t, from.Samples[2*partBlock*want:2*partBlock*(want+1)], got, "frame %d", number)
			}
		})
	}
}

// TestSeekUnseenZero checks seeks past foreign frames that start at 0 and come before others. Measure has not looked at
// them, and the headers after the number 0 tell the others apart as well.
func TestSeekUnseenZero(t *testing.T) {
	t.Parallel()

	const frames = 1200

	made, foreign := flactest.FixedRecording(158, 2, frames, partBlock), flactest.FixedRecording(159, 2, 1100, partBlock)
	audio := slices.Clone(made.Frames)

	copy(audio[200:240], foreign.Frames)
	copy(audio[600:640], foreign.Frames[1040:])

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)
	require.Empty(t, walker.Parts, "Measure has seen them")

	// The first of these seeks reads the headers.
	requireAt(t, walker, made, 266*partBlock, "first seek")

	for at := range frames {
		if at < 200 || at >= 240 && at < 600 || at >= 640 {
			requireAt(t, walker, made, int64(at*partBlock+3), "later seek")
		}
	}
}

// TestSeekCounted checks a seek to a sample that the stream lacks, beside foreign frames whose numbers count samples and
// name that one. The walker counts their numbers as those of the stream, so they are no guide to it.
func TestSeekCounted(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(158, 2, 600, partBlock)
	audio := slices.Clone(made.Frames[:300])

	for number := range uint64(8) {
		audio = append(audio, flactest.Noise(9000+number, 2, partBlock, 16).Frame((301+number)*partBlock))
	}

	audio = append(audio, made.Frames[310:]...)

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	for _, number := range []int64{300, 302, 308, 309} {
		require.NoError(t, Find(t.Context(), walker, number*partBlock+5))
		assert.Equal(t, int64(310*partBlock), walker.Index(), "frame %d", number)
	}

	requireAt(t, walker, made, 299*partBlock+5, "before them")
	requireAt(t, walker, made, 310*partBlock+5, "after them")
}

// TestSeekCrowdedEnd checks the length of a stream with more foreign parts than are told apart, and a seek to it. Some
// of the foreign frames have the index of the end.
func TestSeekCrowdedEnd(t *testing.T) {
	t.Parallel()

	const frames = 3000

	made, foreign := flactest.FixedRecording(158, 2, frames, partBlock), flactest.FixedRecording(159, 2, frames+600, partBlock)

	// Each case gives the number of the first frame in a foreign part. at counts the frames from the first of these parts.
	for name, from := range map[string]func(at int) int{
		"lower numbers":           func(at int) int { return 10 + at/20 },
		"higher numbers":          func(at int) int { return frames - 2 + at/20 },
		"higher ones that go on":  func(at int) int { return frames - 2 + at/5 },
		"both, the last ones low": func(at int) int { return frames - 2 - at },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			audio := slices.Clone(made.Frames)
			for at := 100; at < frames-100; at += 20 {
				copy(audio[at:at+4], foreign.Frames[from(at-100):])
			}

			for _, total := range []uint64{0, frames * partBlock} {
				file := append(flactest.FixedInfo(partBlock, total), slices.Concat(audio...)...)

				walker := checkLength(t, file, frames*partBlock, "with a length of %d", total)

				require.NoError(t, Find(t.Context(), walker, frames*partBlock))
				require.Equal(t, int64(frames*partBlock), walker.Index(), "with a length of %d", total)

				_, err := walker.Read(make([]int32, 2))
				assert.Equal(t, io.EOF, err, "with a length of %d", total)
			}
		})
	}
}

// TestSeekOnlyForeign checks seeks to samples that only foreign frames hold, and to the silence between those. Read gives
// both, so a seek leads to them whatever the numbers of the frames count and however long their blocks are.
func TestSeekOnlyForeign(t *testing.T) {
	t.Parallel()

	made, wide := flactest.FixedRecording(158, 2, 1200, partBlock), flactest.FixedRecording(159, 2, 310, 2*partBlock)
	info := flactest.FixedInfo(partBlock, 0)

	// The numbers of these count samples, so they are below the index of the first frame.
	counted := make([][]byte, 0, 3)
	for number := range uint64(cap(counted)) {
		counted = append(counted, flactest.Noise(9000+number, 2, partBlock, 16).Frame(440+number*partBlock))
	}

	// samples are where the seeks go to.
	for name, test := range map[string]struct {
		file    []byte
		samples []int64
	}{
		"numbers that count samples": {
			slices.Concat(info, made.Part(300, 400), slices.Concat(counted...), made.From(700)),
			[]int64{35205, 38405, 41605, 48005},
		},
		"a longer block before a gap": {
			slices.Concat(info, made.Part(0, 300), wide.From(300), made.From(330)),
			[]int64{24800, 24850, 24879},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := openFile(t.Context(), bytes.NewReader(test.file))
			require.NoError(t, err)

			played := play(walker)

			for _, sample := range test.samples {
				require.NoError(t, Find(t.Context(), walker, sample))
				require.Equal(t, sample, walker.Index())

				rest := play(walker).samples
				assert.True(t, slices.Equal(played.samples[len(played.samples)-len(rest):], rest), "sample %d", sample)
			}

			assert.NotEmpty(t, walker.Parts)
		})
	}
}

// TestSeekWrongNumbers checks that seeks end in a file whose numbers do not go up.
func TestSeekWrongNumbers(t *testing.T) {
	t.Parallel()

	const frames, size = 300, 500

	// Each case gives the number of the frame at each place.
	for name, number := range map[string]func(at uint64) uint64{
		"every number the same": func(uint64) uint64 { return 0 },
		"going down":            func(at uint64) uint64 { return frames - at },
		"in no order":           func(at uint64) uint64 { return at * 7919 % frames },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := make([]byte, 0, 2*2*frames*(size+10))
			for at := range uint64(frames) {
				file = append(file, flactest.Noise(at, 2, size, 16).Frame(number(at))...)
			}

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length := walker.Position.Limit.Sample

			for sample := int64(0); sample <= length; sample += 1 + length/50 {
				require.NoError(t, Find(t.Context(), walker, sample))

				_, err = walker.Read(make([]int32, 1000))
				require.True(t, err == nil || err == io.EOF, "%v", err) //nolint:errorlint // Read gives it unwrapped.
			}
		})
	}
}

// TestSeekLongDamage checks that a seek into a gap gives what is left of a decode from the start, when only a part of the
// gap has damaged frames and the rest is missing without a trace. The silence there depends on all damaged frames since the
// last whole one, wherever they are.
func TestSeekLongDamage(t *testing.T) {
	t.Parallel()

	const (
		start, half, whole = 20, 80, 140
		// silent is the first frame that silence can stand for, as many frames before the whole one as were seen and 50.
		silent = whole - (half - start) - 50
	)

	// Each case has the first damaged frame of the gap.
	for name, damaged := range map[string]int{"damaged frames first": start, "damaged frames last": half} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made := flactest.FixedRecording(231, 2, 300, partBlock)

			for at := start; at < whole; at++ {
				made.Frames[at] = nil
			}

			for at := damaged; at < damaged+half-start; at++ {
				made.Frames[at] = flactest.Damaged(flactest.Silence(2, partBlock).ConstantFrame(uint64(at)))
			}

			clear(made.Samples[2*start*partBlock : 2*whole*partBlock])

			walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), made.From(0)...)))
			require.NoError(t, err)

			for _, number := range []int{100, silent, half - 1, half, half + 1, whole - 1, whole} {
				sample := int64(number*partBlock + 3)

				require.NoError(t, Find(t.Context(), walker, sample))
				require.Equal(t, sample, walker.Index())
				assert.True(t, slices.Equal(made.Samples[2*sample:], play(walker).samples), "sample %d", sample)
			}

			require.NotEmpty(t, walker.Parts)
		})
	}
}
