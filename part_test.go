// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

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
)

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
	found.within.start.sample = ranges[0][0] * partBlock

	var offset int64

	for _, each := range ranges {
		headers := make([]frame.Header, 0, each[1]-each[0])
		for number := each[0]; number < each[1]; number++ {
			headers = append(headers, numbered(number, 80, false))
		}

		row := rowOf(offset, 80, headers...)
		offset = row.end.offset

		found.stretches = append(found.stretches, row)
	}

	for at := 1; at < len(origins); at++ {
		found.assign(at, origins[at])
	}

	return found
}

// TestSurveyParts checks the order and the bounds of the parts. Those of the origins that the stream starts and ends with
// come first, then those of the largest of the others. Parts with lower numbers than the first one count only when their
// origin is larger than the first one.
func TestSurveyParts(t *testing.T) {
	t.Parallel()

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
		found := surveyOf(test.origins, test.ranges...)
		got := make([][2]int64, 0, len(test.want))
		stream := scope{limit: place{offset: test.limit * frameBytes, sample: 100 * partBlock}, found: partBlock}

		for _, each := range found.parts(stream) {
			require.Zero(t, each.low.offset%frameBytes, name)

			got = append(got, [2]int64{each.low.offset / frameBytes, each.high.offset / frameBytes})
		}

		assert.Equal(t, test.want, got, name)
	}

	// The largest origin comes last once some of its frames are known to be foreign.
	found := surveyOf([]int{0, 1, 2, 3}, [2]int64{0, 50}, [2]int64{60, 65}, [2]int64{40, 70}, [2]int64{80, 85})
	assert.Equal(t, []int{0, 3, 2, 1}, found.rank(90*frameBytes, partBlock))

	found.origins[2].foreign = true
	assert.Equal(t, []int{0, 3, 1, 2}, found.rank(90*frameBytes, partBlock))
}

// TestOpenParts checks that Open keeps what it has found out about foreign frames, so that no seek has to read the headers
// again.
func TestOpenParts(t *testing.T) {
	t.Parallel()

	_, audio := strays{600, 300, 10, 900, 80}.parts()

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	want := []int64{0, 310 * partBlock, 900 * partBlock}
	got := make([]int64, 0, len(want))

	for _, each := range decoder.parts {
		got = append(got, each.low.sample)
	}

	assert.Equal(t, want, got)
	assert.Equal(t, int64(0), decoder.position.last.Number, "the decoder stands at the start")
}

// TestPartOf checks which part a sample is searched in.
func TestPartOf(t *testing.T) {
	t.Parallel()

	found := surveyOf([]int{0, 1, 0}, [2]int64{0, 50}, [2]int64{90, 120}, [2]int64{55, 100})

	decoder := new(Decoder)
	decoder.position.scope = scope{start: place{offset: -42, sample: 0}, limit: place{offset: 12500, sample: 100 * partBlock}, found: partBlock}

	whole := part{low: decoder.position.start, high: decoder.position.limit, before: decoder.position.start}
	assert.Equal(t, whole, decoder.partOf(10*partBlock), "the whole file, while there are no parts")

	decoder.parts = found.parts(decoder.position.scope)

	first := part{low: decoder.position.start, high: place{offset: 5000, sample: 50 * partBlock}, before: decoder.position.start}
	foreign := part{low: place{offset: 5000, sample: 90 * partBlock, stream: 5000}, high: place{offset: 8000, sample: 120 * partBlock}, before: place{offset: 4900, sample: 49 * partBlock, stream: 4900}}
	last := part{low: place{offset: 8000, sample: 55 * partBlock, stream: 8000}, high: decoder.position.limit, before: place{offset: 7900, sample: 119 * partBlock, stream: 7900}}

	for name, test := range map[string]struct {
		number int64
		want   part
	}{
		"the start":            {0, first},
		"a frame of the first": {49, first},
		"a gap":                {50, last},
		"a frame of the last":  {55, last},
		"one that comes twice": {95, last},
		"the end":              {100, last},
	} {
		assert.Equal(t, test.want, decoder.partOf(test.number*partBlock), name)
	}

	decoder.position.limit.sample, decoder.parts[1].high.sample = 130*partBlock, 100*partBlock
	assert.Equal(t, foreign, decoder.partOf(110*partBlock), "one that only foreign frames have")
}

// TestSeekMidway checks where seeks lead in streams that start midway, and in those with foreign frames before the first
// one of their own. An index below that of the start leads to the start when only foreign frames have it.
func TestSeekMidway(t *testing.T) {
	t.Parallel()

	made, foreign := flactest.FixedRecording(164, 2, 600, partBlock), flactest.FixedRecording(165, 2, 800, partBlock)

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
		file := append(flactest.FixedInfo(partBlock, 600*partBlock), slices.Concat(test.audio...)...)

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		start := decoder.Position()

		for number, want := range test.want {
			from := made
			if want*partBlock == start {
				from = test.first
			}

			got := make([]int32, 2*partBlock)

			require.NoError(t, decoder.Seek(t.Context(), number*partBlock), name)
			require.Equal(t, want*partBlock, decoder.Position(), "%s: frame %d", name, number)

			_, err = decoder.Read(got)
			require.NoError(t, err)
			assert.Equal(t, from.Samples[2*partBlock*want:2*partBlock*(want+1)], got, "%s: frame %d", name, number)
		}
	}
}

// TestSeekUnseenZero checks seeks past foreign frames that start at 0 and come before others. Open has not looked at
// them, and the headers after the number 0 tell the others apart as well.
func TestSeekUnseenZero(t *testing.T) {
	t.Parallel()

	const frames = 1200

	made, foreign := flactest.FixedRecording(158, 2, frames, partBlock), flactest.FixedRecording(159, 2, 1100, partBlock)
	audio := slices.Clone(made.Frames)

	copy(audio[200:240], foreign.Frames)
	copy(audio[600:640], foreign.Frames[1040:])

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)
	require.Empty(t, decoder.parts, "Open has seen them")

	// The first of these seeks reads the headers.
	requireAt(t, decoder, made, 266*partBlock, "first seek")

	for at := range frames {
		if at < 200 || at >= 240 && at < 600 || at >= 640 {
			requireAt(t, decoder, made, int64(at*partBlock+3), "later seek")
		}
	}
}

// TestSeekCounted checks a seek to a sample that the stream lacks, beside foreign frames whose numbers count samples and
// name that one. The decoder counts their numbers as those of the stream, so they are no guide to it.
func TestSeekCounted(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(158, 2, 600, partBlock)
	audio := slices.Clone(made.Frames[:300])

	for number := range uint64(8) {
		audio = append(audio, flactest.Noise(9000+number, 2, partBlock, 16).Frame((301+number)*partBlock))
	}

	audio = append(audio, made.Frames[310:]...)

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	for _, number := range []int64{300, 302, 308, 309} {
		require.NoError(t, decoder.Seek(t.Context(), number*partBlock+5))
		assert.Equal(t, int64(310*partBlock), decoder.Position(), "frame %d", number)
	}

	requireAt(t, decoder, made, 299*partBlock+5, "before them")
	requireAt(t, decoder, made, 310*partBlock+5, "after them")
}

// TestSeekGapStats checks that a seek into a gap counts the bytes passed over before the next frame, as a decode from
// the start does. One that is canceled there counts nothing.
func TestSeekGapStats(t *testing.T) {
	t.Parallel()

	made, foreign := flactest.FixedRecording(158, 2, 600, partBlock), flactest.FixedRecording(159, 2, 110, partBlock)
	file := slices.Concat(
		flactest.FixedInfo(partBlock, 0), made.Part(0, 300), foreign.From(100), make([]byte, 5000), made.From(330),
	)

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 325*partBlock))

	// Open has given the first frame.
	want := Stats{Frames: 2, Resyncs: 1, Silenced: 5 * partBlock}
	assert.Equal(t, want, decoder.Stats())

	canceled := &endingContext{Context: t.Context(), checks: 0}
	require.ErrorIs(t, decoder.Seek(canceled, 325*partBlock), context.Canceled)
	assert.Equal(t, want, decoder.Stats())
}

// TestSeekStartStats checks that a seek to the start counts no bytes that an earlier one has passed over.
func TestSeekStartStats(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(158, 2, 600, partBlock)
	file := slices.Concat(flactest.FixedInfo(partBlock, 0), made.Part(100, 300), make([]byte, 5000), made.From(330))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 330*partBlock))

	want := decoder.Stats()

	require.NoError(t, decoder.Seek(t.Context(), 0))

	want.Frames++
	assert.Equal(t, want, decoder.Stats())
}

// TestSeekCrowdedEnd checks the length of a stream with more foreign parts than are told apart, and a seek to it. Some
// of the foreign frames have the index of the end.
func TestSeekCrowdedEnd(t *testing.T) {
	t.Parallel()

	const frames = 3000

	made, foreign := flactest.FixedRecording(158, 2, frames, partBlock), flactest.FixedRecording(159, 2, frames+600, partBlock)

	for name, from := range map[string]func(at int) int{
		"lower numbers":           func(at int) int { return 10 + at/20 },
		"higher numbers":          func(at int) int { return frames - 2 + at/20 },
		"higher ones that go on":  func(at int) int { return frames - 2 + at/5 },
		"both, the last ones low": func(at int) int { return frames - 2 - at },
	} {
		audio := slices.Clone(made.Frames)
		for at := 100; at < frames-100; at += 20 {
			copy(audio[at:at+4], foreign.Frames[from(at-100):])
		}

		for _, total := range []uint64{0, frames * partBlock} {
			file := append(flactest.FixedInfo(partBlock, total), slices.Concat(audio...)...)

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err, name)

			length, _ := decoder.Len()
			require.Equal(t, int64(frames*partBlock), length, "%s, total %d", name, total)
			require.NoError(t, decoder.Seek(t.Context(), length), name)
			require.Equal(t, length, decoder.Position(), "%s, total %d", name, total)

			_, err = decoder.Read(make([]int32, 2))
			assert.Equal(t, io.EOF, err, "%s, total %d", name, total)
		}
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
		decoder, err := Open(t.Context(), bytes.NewReader(test.file))
		require.NoError(t, err, name)

		played := play(t, decoder)

		for _, sample := range test.samples {
			require.NoError(t, decoder.Seek(t.Context(), sample), name)
			require.Equal(t, sample, decoder.Position(), name)

			rest := play(t, decoder).samples
			assert.True(t, slices.Equal(played.samples[len(played.samples)-len(rest):], rest), "%s: sample %d", name, sample)
		}

		assert.NotEmpty(t, decoder.parts, name)
	}
}
