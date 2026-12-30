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

// TestLenOtherStream checks that the length and seeks are those of the stream that a file starts with, and
// that Read plays on into the ones after it.
func TestLenOtherStream(t *testing.T) {
	t.Parallel()

	const size = 80

	first := flactest.FixedRecording(100, 2, 600, size)

	short := flactest.FixedRecording(101, 2, 600, size)
	end := flactest.Noise(102, 2, size/2, 16)
	short.Add(end, end.Header(600))

	cut := flactest.FixedRecording(103, 2, 600, size)
	cut.Frames[599] = flactest.Damaged(cut.Frames[599])
	clear(cut.Samples[2*599*size:])

	// Each case has the streams of a file, one after the other.
	for name, streams := range map[string][]*flactest.Recording{
		"of the same length":            {first, flactest.FixedRecording(105, 2, 600, size)},
		"that is shorter":               {first, flactest.FixedRecording(106, 2, 90, size)},
		"that is longer":                {first, flactest.FixedRecording(107, 2, 2000, size)},
		"with longer blocks":            {first, flactest.FixedRecording(108, 2, 200, 4*size)},
		"with shorter blocks":           {first, flactest.FixedRecording(109, 2, 1500, size/4)},
		"of a single frame":             {first, flactest.FixedRecording(110, 2, 1, size)},
		"after a few frames":            {flactest.FixedRecording(111, 2, 3, size), flactest.FixedRecording(112, 2, 600, 3*size)},
		"after a shorter last frame":    {short, flactest.FixedRecording(113, 2, 600, 2*size)},
		"after a damaged last frame":    {cut, flactest.FixedRecording(114, 2, 600, size)},
		"with sample numbers":           {first, flactest.VariableRecording(true)},
		"with unmarked sample numbers":  {first, flactest.VariableRecording(false)},
		"after unmarked sample numbers": {flactest.VariableRecording(false), first},
		"twice":                         {first, flactest.FixedRecording(115, 2, 300, size), flactest.FixedRecording(116, 2, 900, 2*size)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, want := streams[0].From(0), slices.Clone(streams[0].Samples)

			for _, stream := range streams[1:] {
				file, want = append(file, stream.From(0)...), append(want, stream.Samples...)
			}

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length := walker.Position.Limit.Sample
			require.Equal(t, int64(len(streams[0].Samples)/2), length)

			got := make([]int32, 2*size)

			for sample := int64(0); sample < length-size; sample += 1 + length/70 {
				require.NoError(t, Find(t.Context(), walker, sample))

				_, err = walker.Read(got)
				require.NoError(t, err)
				require.Equal(t, want[2*sample:2*(sample+size)], got, "sample %d", sample)
			}

			for _, sample := range []int64{length - size/4, length, 0} {
				require.NoError(t, Find(t.Context(), walker, sample))
				assert.Equal(t, sample, walker.Index())

				got, err := flactest.ReadAll(walker.Read, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, want[2*sample:], got)
			}
		})
	}
}

// TestSurveyAdd checks which frames join the last stretch of a survey.
func TestSurveyAdd(t *testing.T) {
	t.Parallel()

	// traced is the number of stretches with a known origin, and want is the number of all stretches afterward.
	for name, test := range map[string]struct {
		number int64
		marked bool
		traced int
		want   int
	}{
		"the next one":          {number: 50, marked: false, traced: 0, want: 1},
		"another one":           {number: 40, marked: false, traced: 0, want: 2},
		"after a marker":        {number: 50, marked: true, traced: 0, want: 2},
		"after a known stretch": {number: 50, marked: false, traced: 1, want: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf(nil, [2]int64{0, 50})
			found.traced, found.stretches[0].marked = test.traced, test.marked

			assert.True(t, found.add(new(rowOf(found.stretches[0].end.Offset, 80, numbered(test.number, 80, false)))))
			assert.Len(t, found.stretches, test.want)
		})
	}

	found := &survey{stretches: slices.Repeat([]stretch{rowOf(0, 80, numbered(5, 80, false))}, maxStretches)}
	assert.False(t, found.add(new(rowOf(0, 80, numbered(5, 80, false)))), "without room")
	assert.Len(t, found.stretches, maxStretches, "without room")
}

// TestSurveyAddAfter checks where the next stretch starts when the numbers go on from a block that can be shorter than
// those before it. Some frames are missing right before that block.
func TestSurveyAddAfter(t *testing.T) {
	t.Parallel()

	const size, short = 80, 40

	// Each case has the last block of the first stretch and the frame that comes after it.
	for name, test := range map[string]struct {
		// last is the size of the last block of the first stretch, whose number is 55.
		last   int
		number int64
		block  int
		marked bool
		// want is the number of the first frame of the next stretch.
		want int64
	}{
		"others of its size":    {last: short, number: 56, block: short, marked: false, want: 55},
		"others of another one": {last: short, number: 56, block: 30, marked: false, want: 56},
		"other numbers":         {last: short, number: 60, block: short, marked: false, want: 60},
		"after a marker":        {last: short, number: 56, block: short, marked: true, want: 56},
		"after a full block":    {last: size, number: 56, block: size, marked: false, want: 56},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf([]int{0}, [2]int64{0, 50})
			whole := found.stretches[0]

			found.stretches[0].add(timeline.Frame{Offset: whole.end.Offset, Stream: whole.end.Stream, Header: numbered(55, test.last, false)})
			found.stretches[0].marked = test.marked

			require.True(t, found.add(new(rowOf(whole.end.Offset+frameBytes, size, numbered(test.number, test.block, false)))))

			first, next := &found.stretches[0], &found.stretches[1]
			assert.Equal(t, test.want, next.first.Header.Number)
			assert.Equal(t, test.number, next.last.Header.Number)

			// Without that block, the first stretch is what it was before.
			if test.want == 55 {
				assert.Equal(t, timeline.Place{Offset: first.until, Sample: first.next, Stream: first.until}, first.end)
				assert.Equal(t, []any{whole.last, whole.next, whole.until}, []any{first.last, first.next, next.first.Offset})
			}
		})
	}
}

// TestSurveyCut checks how far the last stretch goes when frames after it are not told apart.
func TestSurveyCut(t *testing.T) {
	t.Parallel()

	// Each case has the same two stretches, and another end of the file or length in STREAMINFO.
	for name, test := range map[string]struct {
		// total is the length in STREAMINFO, and limit is where the file ends, both in frames.
		total, limit int64
		// foreign reports whether the last stretch is, and moved whether it goes up to that end.
		foreign, moved bool
	}{
		"higher":                      {0, 120, false, true},
		"as high":                     {0, 100, false, true},
		"lower":                       {0, 60, false, false},
		"lower after foreign frames":  {0, 60, true, true},
		"at the length":               {100, 60, true, false},
		"at the length, and so is it": {100, 100, true, true},
		"past the length":             {60, 60, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf([]int{0, 1}, [2]int64{0, 50}, [2]int64{40, 100})
			found.within.Total, found.origins[1].foreign = test.total*partBlock, test.foreign

			limit, last := timeline.Place{Offset: 900 * frameBytes, Sample: test.limit * partBlock, Stream: 900 * frameBytes}, &found.stretches[1]

			found.crowded, found.within.Limit = true, limit
			found.cut()

			// The stream itself goes on after foreign frames and those past the length.
			assert.Equal(t, test.moved, last.end == limit)
			assert.Equal(t, test.moved && (test.foreign || test.total > 0), last.origin == 0)
		})
	}

	// The last block can be shorter than its number counts.
	found, limit := surveyOf([]int{0}, [2]int64{0, 50}), timeline.Place{Offset: 60 * frameBytes, Sample: 50*partBlock - 50, Stream: 60 * frameBytes}
	found.stretches[0].end.Sample -= 50
	found.crowded, found.within.Limit = true, limit

	found.cut()
	assert.Equal(t, limit, found.stretches[0].end, "a short last block")

	limit.Sample, found.within.Total = 40*partBlock, 40*partBlock
	found.within.Limit = limit

	found.cut()
	assert.Equal(t, limit, found.stretches[0].end, "the first origin goes past the length")
}

// TestCutVideo checks that what lies after the frames that are told apart is taken to hold as much of the FLAC stream as
// what lies before, however little the last stretch shows of that.
func TestCutVideo(t *testing.T) {
	t.Parallel()

	// Each case has the number of bytes that the last stretch shows.
	for name, bytes := range map[string]int64{"one frame": frameBytes, "nothing": 0} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf([]int{0, 0}, [2]int64{0, 49}, [2]int64{49, 50})
			last := &found.stretches[1]

			last.end.Offset = last.first.Offset + bytes

			// Half the bytes are those of a video.
			for at := range found.stretches {
				row := &found.stretches[at]

				row.first.Stream, row.end.Stream = row.first.Offset/2, row.end.Offset/2
			}

			found.crowded, found.within.Limit = true, timeline.Place{Offset: 90 * frameBytes, Sample: 90 * partBlock}
			found.cut()

			assert.Equal(t, int64(41*frameBytes/2), last.bytes())
		})
	}
}

// TestSeekLenOther checks that a seek to the damaged end of a stream leaves the numbers of the next one to count blocks
// of another size. A damaged frame in it then gives as many silent samples as without the seek.
func TestSeekLenOther(t *testing.T) {
	t.Parallel()

	const frames, size, block = 100, 80, 160

	first, second := flactest.FixedRecording(165, 2, frames, size), flactest.FixedRecording(166, 2, frames, block)

	first.Frames[frames-1], second.Frames[30] = flactest.Damaged(first.Frames[frames-1]), flactest.Damaged(second.Frames[30])

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(flactest.FixedInfo(size, 0), first.From(0), second.From(0))))
	require.NoError(t, err)

	length := walker.Position.Limit.Sample
	require.Equal(t, int64(frames*size), length)

	for _, left := range []int64{0, 10, size, 2 * size} {
		require.NoError(t, Find(t.Context(), walker, length-left))

		got, err := flactest.ReadAll(walker.Read, 1024)
		require.ErrorIs(t, err, io.EOF)
		assert.Len(t, got, int(2*(left+frames*block)), "%d samples before the end", left)
	}
}
