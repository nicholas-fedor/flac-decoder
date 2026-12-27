// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestLenOtherAudio checks that other audio in the place of a frame starts another stream, when no marker shows it. Two
// streams can both start with silence, so the last frames that both have count too.
func TestLenOtherAudio(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	first, other := flactest.FixedRecording(134, 2, frames, size), flactest.FixedRecording(135, 2, 700, size)

	third := flactest.FixedRecording(119, 2, 700, size).From(0)

	// The indexes of this stream go up from those of a short one, but its numbers go down.
	late := flactest.FixedRecording(125, 2, 90, 400).From(3)

	// quiet returns the first stream and quietOther the other one, with some silent frames at the start.
	quiet := func(silent int) []byte { return quietStream(134, silent, frames, size).From(0) }
	quietOther := func(silent, from int) []byte { return quietStream(135, silent, 700, size).From(from) }

	for name, test := range map[string]struct {
		first []byte
		other []byte
		total uint64
		want  int64
	}{
		"without its first frames":     {first.From(0), other.From(7), 0, frames * size},
		"with a wrong total":           {first.From(0), other.From(7), 500 * size, frames * size},
		"with sample numbers":          {first.From(0), flactest.VariableRecording(true).From(10), 0, frames * size},
		"with unmarked sample numbers": {first.From(0), flactest.VariableRecording(false).From(3), 0, frames * size},
		"all of those after one frame": {first.Frames[0], flactest.VariableRecording(false).From(0), 0, size},
		"after shorter blocks":         {first.Part(0, 10), late, 10 * size, 10 * size},
		"after sample numbers":         {flactest.VariableRecording(false).Part(0, 5), late, 570, 570},
		"after a long gap":             {append(first.From(0), make([]byte, 200<<10)...), other.From(300), 0, frames * size},
		"after a single frame":         {first.Frames[0], other.From(0), 0, size},
		"a few frames before a third":  {first.Part(0, 200), append(other.Part(190, 250), third...), 0, 200 * size},
		"when the first lacks it":      {append(first.Part(0, 7), first.From(8)...), other.From(7), 0, frames * size},
		"both start with silence":      {quiet(3), quietOther(3, 0), 0, frames * size},
		"both go on with silence":      {quiet(8), quietOther(8, 1), 0, frames * size},
		"both are silent for longer":   {quiet(9), quietOther(9, 1), 0, frames * size},
		"that, with a right total":     {quiet(9), quietOther(9, 1), frames * size, frames * size},
		"that, from the number 0":      {quiet(9), quietOther(9, 0), 0, frames * size},
		"that, with a wrong total":     {quiet(9), quietOther(9, 0), 500 * size, frames * size},
		"repeat of the first ones":     {first.From(0), first.From(0), frames * size, frames * size},
		"repeat of silence":            {quiet(3), quiet(3), frames * size, frames * size},
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(flactest.FixedInfo(size, test.total), test.first, test.other)))
		require.NoError(t, err, name)

		assert.Equal(t, test.want, walker.Position.Limit.Sample, name)
	}
}

// TestCompare checks the comparison of two stretches whose numbers count samples, in a file whose first stream counts
// frames. One of the first eight frames has to differ, or one of the last eight when the first ones are silent. Frames
// that one of the two lacks show nothing.
func TestCompare(t *testing.T) {
	t.Parallel()

	const size, count = 80, 20

	made := flactest.FixedRecording(188, 2, 40, size)

	// counted returns frames that count samples, with other audio in one of them. The first ones can be silent.
	counted := func(changed uint64, silent int) [][]byte {
		run := make([][]byte, 0, count)

		for number := range uint64(count) {
			part := flactest.Noise(200+number, 2, size, 16)

			switch {
			case number == changed:
				part = flactest.Noise(300, 2, size, 16)
			case number < uint64(silent):
				part = flactest.Silence(2, size)
			default:
			}

			run = append(run, part.Frame((100+number)*size))
		}

		return run
	}

	same, quiet, still := counted(timeline.Unknown, 0), counted(timeline.Unknown, 8), counted(timeline.Unknown, count)
	fading := slices.Concat(same[:3], still[3:])

	for name, test := range map[string]struct {
		before, again [][]byte
		want          likeness
	}{
		"the same":                      {same, same, likenessSame},
		"another eighth":                {same, counted(7, 0), likenessOther},
		"another ninth":                 {same, counted(8, 0), likenessSame},
		"another one near the end":      {same, counted(15, 0), likenessSame},
		"without the first ones":        {same, same[3:], likenessSame},
		"other after a lost one":        {same, slices.Concat(counted(5, 0)[:3], counted(5, 0)[4:]), likenessOther},
		"silent at first":               {quiet, quiet, likenessSame},
		"another one in the middle":     {quiet, counted(10, 8), likenessSame},
		"another one of the last eight": {quiet, counted(12, 8), likenessOther},
		"without the last ones":         {quiet, quiet[:15], likenessSame},
		"other in the last one of them": {quiet, counted(14, 8)[:15], likenessOther},
		"other in the third one there":  {quiet, counted(9, 8)[:15], likenessOther},
		"silent as a whole":             {still, still, likenessSilent},
		"silent after three":            {fading, fading, likenessSame},
	} {
		audio := slices.Concat(made.Frames[:20], test.before, made.Frames[:1], test.again)

		walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, 0), slices.Concat(audio...)...)))
		require.NoError(t, err)

		walker.Position.Limit = timeline.Nowhere()

		found, err := explorer{walk: walker}.stretches(t.Context())
		require.NoError(t, err)

		require.GreaterOrEqual(t, len(found.stretches), 4, name)

		walker.Source.AllowWork()

		shown, err := explorer{walk: walker}.compare(t.Context(), &found, &found.stretches[len(found.stretches)-1], &found.stretches[1])
		require.NoError(t, err)
		assert.Equal(t, test.want, shown, name)
	}
}

// TestLenRestart checks the length when the stream starts again with its first frame, as where a download broke off. The
// audio tells that from another stream, whatever the length in STREAMINFO is.
func TestLenRestart(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := flactest.FixedRecording(210, 2, 400, size).Frames, flactest.FixedRecording(211, 2, 400, size).Frames
	copied, foreign := flactest.FixedInfo(size, 0), flactest.FixedInfo(size, 900*size)

	silent, mixed := quietStream(210, 12, 400, size).Frames, slices.Concat(made[:30], other[30:])
	quietOther := quietStream(211, 12, 400, size).Frames
	damage := slices.Repeat([][]byte{make([]byte, len(made[90]))}, 12)

	pausing := slices.Concat(made[:80], quietStream(210, 100, 400, size).Frames[80:])

	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"further than before":        {slices.Concat(made[:100], made), 400},
		"less far":                   {slices.Concat(made, made[:100]), 400},
		"after a copy":               {slices.Concat(made[:100], [][]byte{copied}, made), 400},
		"three times":                {slices.Concat(made[:100], made[:50], made[:300]), 300},
		"after one frame":            {slices.Concat(made[:1], made[:300]), 300},
		"with silence first":         {slices.Concat(silent[:100], silent), 400},
		"with a lost frame":          {slices.Concat(made[:100], made[:40], made[41:300]), 300},
		"damaged at the first end":   {slices.Concat(made[:100], made[:90], damage, made[102:300]), 300},
		"that, with silence first":   {slices.Concat(silent[:100], silent[:90], damage, silent[102:300]), 300},
		"another one damaged there":  {slices.Concat(made[:100], mixed[:90], damage, mixed[102:300]), 100},
		"with frames gone at once":   {slices.Concat(made[:100], made[:100], made[115:300]), 300},
		"with silence before it":     {slices.Concat(pausing[:100], pausing), 400},
		"with silence twice":         {slices.Concat(silent[:100], silent[:5], silent), 400},
		"before another stream":      {slices.Concat(made[:100], made[:300], other), 300},
		"before a later part of one": {slices.Concat(made[:100], made[:300], [][]byte{foreign}, other[350:]), 300},
		"another silent stream":      {slices.Concat(silent[:100], quietOther), 100},
		"another with its start":     {slices.Concat(made[:100], mixed), 100},
		"another without some":       {slices.Concat(silent[:100], quietOther[3:]), 100},
		"another after a repeat":     {slices.Concat(made[:20], made[10:200], mixed), 200},
		"a repeat after another":     {slices.Concat(made[:100], [][]byte{foreign}, other[150:200], made[20:40]), 100},
		"a new start after another":  {slices.Concat(made[:100], [][]byte{foreign}, other[150:200], made[:40]), 100},
		"joined midway":              {slices.Concat(made[300:380], made, other[:350]), 400},
		"another broken in it":       {slices.Concat(made[:100], mixed[:20], mixed[10:300]), 100},
		"that, with a gap":           {slices.Concat(made[:100], [][]byte{foreign}, mixed[:12], mixed[15:300]), 100},
		"another with it twice":      {slices.Concat(made[:100], mixed[:300], mixed[:5]), 100},
		"after another STREAMINFO":   {slices.Concat(made[:100], [][]byte{foreign}, mixed), 100},
		"all of it is in the second": {slices.Concat(made[:20], [][]byte{foreign}, mixed), 20},
	} {
		// The last two lengths are below the end of every stream here, and above it.
		for _, total := range []uint64{0, uint64(test.want), 10, 800} {
			marked := slices.Clone(test.audio)

			for at, piece := range marked {
				if bytes.Equal(piece, copied) {
					marked[at] = flactest.FixedInfo(size, total*size)
				}
			}

			walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, total*size), slices.Concat(marked...)...)))
			require.NoError(t, err, name)

			assert.Equal(t, test.want*size, walker.Position.Limit.Sample, "%s, with a length of %d", name, total)
		}
	}
}

// TestSeekRestart checks that a seek leads to the stream itself when it starts again, or goes on, after another one with
// the same start. The right length in STREAMINFO does not make the two one.
func TestSeekRestart(t *testing.T) {
	t.Parallel()

	const size, frames = 80, 300

	made, other := flactest.FixedRecording(210, 2, frames, size), flactest.FixedRecording(211, 2, 250, size).Frames

	for _, first := range []int{0, 10} {
		audio := slices.Concat(made.Frames[:100], made.Frames[:30], other[30:], made.Frames[first:])

		for _, total := range []uint64{0, frames * size, 10, 900 * size} {
			name := fmt.Sprintf("from %d on, with a length of %d", first, total)

			walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, total), slices.Concat(audio...)...)))
			require.NoError(t, err, name)

			assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample, name)

			for _, sample := range []int{50 * size, 150 * size, 280 * size} {
				require.NoError(t, Find(t.Context(), walker, int64(sample)), name)

				samples := make([]int32, 2*size)

				_, err = walker.Read(samples)
				require.NoError(t, err, name)
				assert.Equal(t, made.Samples[2*sample:2*(sample+size)], samples, "%s, sample %d", name, sample)
			}
		}
	}
}

// TestLenRestartShort checks the length when a stream starts again and foreign frames go on from its shorter last block.
// They count as its own, whether the length in STREAMINFO is right or not.
func TestLenRestartShort(t *testing.T) {
	t.Parallel()

	const size, short = 80, 40

	made := flactest.FixedRecording(210, 2, 299, size).Frames
	audio := slices.Concat(made[:100], made, [][]byte{flactest.Noise(217, 2, short, 16).Frame(299)}, flactest.FixedRecording(211, 2, 305, size).Frames[300:])

	for _, total := range []uint64{0, 299*size + short, 10 * size, 900 * size} {
		walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, total), slices.Concat(audio...)...)))
		require.NoError(t, err)

		assert.Equal(t, int64(305*size), walker.Position.Limit.Sample, "a length of %d", total)
	}
}

// TestLenGapThenOther checks that Measure can compare the frames of the first stream again after it has taken another one out
// of the search. The two share their first frames, so each comparison goes over a long gap.
func TestLenGapThenOther(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := flactest.FixedRecording(216, 2, 210, size).Frames, flactest.FixedRecording(217, 2, 220, size).Frames
	audio := slices.Concat(made[200:], made[:205], made[50:60], made[:maxCompared], other[maxCompared:])

	for _, total := range []uint64{0, 5 * size, 800 * size} {
		file := slices.Concat(flactest.FixedInfo(size, total), slices.Concat(made[:maxCompared]...), make([]byte, 4<<20), slices.Concat(audio...))

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		assert.Equal(t, int64(len(made)*size), walker.Position.Limit.Sample, "a length of %d", total)
	}
}

// TestLenDamagedRepeat checks the length when the numbers go back to frames that are all damaged where they came first.
// The whole frames after those can still show a repeat. They do not show another stream, since they can be foreign.
func TestLenDamagedRepeat(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := flactest.FixedRecording(192, 2, 600, size), flactest.FixedRecording(193, 2, 600, size)

	start := slices.Clone(made.Frames[:200])
	for at := range maxCompared + 2 {
		start[100+at] = flactest.Damaged(start[100+at])
	}

	foreign := slices.Clone(other.Frames[:260])
	for at := range maxCompared {
		foreign[160+at] = flactest.Damaged(foreign[160+at])
	}

	for name, test := range map[string]struct {
		audio [][]byte
		// total is the number of frames by the length in STREAMINFO.
		total uint64
		want  int64
	}{
		"a repeat":       {slices.Concat(start, made.Frames[100:]), 300, 600},
		"another stream": {slices.Concat(start, other.Frames[100:]), 300, 200},
		"foreign frames": {slices.Concat(made.Frames[:160], foreign[160:], made.Frames[160:500]), 500, 500},
		// The last frames that both runs have are foreign in the second one, which ends at that length.
		"a new start": {slices.Concat(made.Frames[:200], made.Frames[:190], other.Frames[190:200], made.Frames[200:400]), 400, 400},
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, test.total*size), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		assert.Equal(t, test.want*size, walker.Position.Limit.Sample, name)
	}
}

// TestWorkUnknownSize checks a seek between foreign frames in a file that gives a size far above its own. The limit of
// the work must not overflow, since the seek then goes to a wrong sample. Measure learns the real size from the end
// of the file.
func TestWorkUnknownSize(t *testing.T) {
	t.Parallel()

	made, audio := strays{1500, 200, 40, 1040, partBlock}.parts()
	file := bytes.NewReader(slices.Concat(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)))

	for _, size := range []int64{file.Size(), 1 << 40, 1 << 61, math.MaxInt64} {
		walker, err := openFile(t.Context(), io.NewSectionReader(file, 0, size))
		require.NoError(t, err)

		requireAt(t, walker, made, 266*partBlock+9, "")
		assert.False(t, walker.Source.Work.Spent(), "size %d", size)
		assert.Equal(t, file.Size(), walker.Source.Size(), "size %d", size)
	}
}

// TestLenManySamples checks that Measure decodes only a limited number of samples to compare frames. A frame of a few
// bytes can hold half a million. It could otherwise go through this file hundreds of times, which takes seconds.
func TestLenManySamples(t *testing.T) {
	t.Parallel()

	const frames, starts = 40, 100

	audio := make([][]byte, 0, frames*(1+starts))

	for number := range uint64(frames) {
		// Each channel is silent.
		audio = append(audio, flactest.LongHeader(number).Frame(make([]byte, 8*3)))
	}

	again := slices.Clone(audio)
	for at := maxCompared; at < frames; at++ {
		again[at] = flactest.Damaged(again[at])
	}

	file := slices.Concat(flactest.VariableInfo(44100, 8, 16), slices.Concat(audio...), bytes.Repeat(slices.Concat(again...), starts))

	assert.Less(t, readsOf(t, file, flactest.ReadSize), 100)
}

// TestSeekLongVideo checks a seek that has to compare frames where a video follows that is far longer than the audio.
// The last byte of the audio can start a frame header, so the search for the next one goes over the whole video.
func TestSeekLongVideo(t *testing.T) {
	t.Parallel()

	made, audio := strays{1500, 200, 40, 1040, partBlock}.parts()
	for !bytes.HasSuffix(audio[len(audio)-1], []byte{0xff}) {
		audio = audio[:len(audio)-1]
	}

	video := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025)), 280)
	alone := slices.Concat(flactest.OggVideo(flactest.FixedInfo(partBlock, 0), func(int, int) int { return 0 }, audio), video)
	next := slices.Concat(flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(partBlock, 0), audio[:10]...)...)

	for name, file := range map[string][]byte{"alone": alone, "before another stream": slices.Concat(alone, next)} {
		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)
		require.Empty(t, walker.Parts, "Measure has not met the foreign frames")

		for _, number := range []int64{266, 100, 700, 250} {
			requireAt(t, walker, made, number*partBlock+9, name)
		}

		require.NotEmpty(t, walker.Parts, "a seek has")
	}
}
