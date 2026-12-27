// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestLenTotal checks which frames end a stream whose length is in STREAMINFO. Foreign ones can also end there or start at
// 0, and the stream itself can look foreign where such frames come first.
func TestLenTotal(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, foreign := flactest.FixedRecording(167, 2, frames, size), flactest.FixedRecording(168, 2, 910, size)

	part, other := made.Part, foreign.Part

	// marker is the start of another stream.
	marker := flactest.FixedInfo(size, 0)

	// counted is another stream of the same length, whose numbers count samples.
	counted := make([][]byte, 0, frames)
	for number := range uint64(frames) {
		counted = append(counted, flactest.Noise(170<<32+number, 2, size, 16).Frame(number*size))
	}

	// Only the header of the last frame shows that the one before it is missing.
	lost := append(make([]byte, len(made.Frames[598])), flactest.Damaged(made.Frames[599])...)

	// The first of these frames can look like the last one of the stream, since it is shorter.
	short := flactest.FixedRecording(169, 2, 661, size/2).From(601)

	// Foreign frames with the same number need so many comparisons that none is left for the frames after them.
	alike := make([][]byte, 0, 20)
	for seed := range uint64(cap(alike)) {
		alike = append(alike, flactest.Noise(174<<32+seed, 2, size, 16).Frame(40))
	}

	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
		// after is the number of frames that Read still gives after a seek to the end, with the silence for lost ones.
		after int
	}{
		"foreign end inside":        {[][]byte{part(0, 150), other(590, 600), part(160, 600)}, frames, 0},
		"foreign start":             {[][]byte{part(0, 150), other(0, 10), part(160, 600), part(500, 520)}, frames, 20},
		"foreign frames first":      {[][]byte{other(0, 20), part(5, 600)}, frames, 0},
		"lost frames after others":  {[][]byte{part(0, 24), other(0, 9), part(33, 200), part(220, 600)}, frames, 0},
		"foreign and damaged end":   {[][]byte{part(0, 150), other(590, 600), part(160, 599), flactest.Damaged(made.Frames[599])}, frames, 0},
		"other numbers end there":   {[][]byte{part(0, 300), slices.Concat(counted[590:]...), part(295, 600)}, frames, 0},
		"a damaged end inside":      {[][]byte{part(0, 300), other(0, 60), part(300, 598), lost, other(0, 500)}, frames, 500},
		"others and a damaged end":  {[][]byte{part(0, 100), other(0, 5), part(105, 598), lost, part(102, 103)}, frames, 1},
		"few with other numbers":    {[][]byte{slices.Concat(counted[:20]...), part(0, 600)}, 20, 600},
		"one of that size at a cut": {[][]byte{part(0, 200), other(0, 600)}, 200, 600},
		"one of that size after it": {[][]byte{part(0, 250), part(260, 600), other(450, 600)}, frames, 150},
		"after a damaged end":       {[][]byte{part(0, 300), part(310, 598), lost, other(200, 600)}, frames, 400},
		"after two such places":     {[][]byte{part(0, 300), other(0, 7), part(300, 598), lost, other(0, 600)}, frames, 600},
		"shorter blocks after it":   {[][]byte{part(0, 600), short}, frames, 31},
		"damaged last frame":        {[][]byte{part(0, 400), part(0, 599), flactest.Damaged(made.Frames[599])}, frames, 0},
		"many starts after a cut":   {[][]byte{part(0, 200), bytes.Repeat(other(0, 2), 300), other(400, 410)}, 200, 660},
		"a damaged start and a cut": {[][]byte{flactest.Damaged(made.Frames[0]), part(1, 300), other(0, 600)}, 300, 600},
		"a lost start and a cut":    {[][]byte{part(5, 300), other(0, 600)}, 300, 600},
		"a gap and a cut":           {[][]byte{part(0, 5), part(15, 200), other(0, 600)}, 200, 600},
		"a repeat after a gap":      {[][]byte{part(0, 20), part(10, 550), part(560, 600), part(570, 600), part(580, 590)}, frames, 40},
		"a repeat of a long repeat": {[][]byte{part(0, 300), part(200, 600), part(400, 600)}, frames, 200},
		"one of that size, again":   {[][]byte{part(0, 240), other(0, 650), other(0, 600)}, 240, 1250},
		"foreign start and a cut":   {[][]byte{part(0, 300), other(0, 4), part(304, 590), other(0, 500)}, 590, 500},
		"a marker after both":       {[][]byte{part(0, 200), other(0, 600), marker, other(0, 650)}, 200, 1250},
		"a foreign marker":          {[][]byte{part(0, 150), marker, other(0, 10), part(160, 600), part(500, 520)}, frames, 20},
		"two foreign markers":       {[][]byte{part(0, 150), marker, other(0, 10), part(160, 300), marker, other(900, 910), part(310, 600), part(9, 10)}, frames, 1},
		"a marker and a later gap":  {[][]byte{part(0, 60), marker, other(0, 9), part(69, 160), part(170, 600)}, frames, 0},
		"others go on after one":    {[][]byte{part(0, 79), marker, other(79, 88), part(85, 600), part(500, 520)}, frames, 20},
		"a marker after an end":     {[][]byte{part(0, 150), other(590, 600), marker, part(160, 600), part(500, 520)}, frames, 20},
		"a marker, then a stream":   {[][]byte{part(0, 150), marker, other(0, 10), part(160, 600), marker, other(620, 650)}, frames, 50},
		"others go on after it":     {[][]byte{part(0, 150), other(0, 10), part(160, 600), marker, other(600, 650)}, frames, 50},
		"after a damaged end too":   {[][]byte{part(0, 150), other(0, 10), part(160, 598), lost, marker, other(600, 650)}, frames, 50},
		"a marker and that size":    {[][]byte{part(0, 100), marker, other(0, 600)}, 100, 600},
		"a marker before a gap":     {[][]byte{part(0, 100), part(50, 100), marker, other(200, 650)}, 100, 500},
		"two markers after a cut":   {[][]byte{part(0, 100), marker, other(0, 600), marker, other(0, 50)}, 100, 650},
		"an early marker and a gap": {[][]byte{part(0, 50), marker, other(100, 650)}, 50, 600},
		"that, up to the length":    {[][]byte{part(0, 50), marker, part(60, 600)}, frames, 0},
		"a repeat before both":      {[][]byte{part(0, 100), part(50, 100), marker, other(0, 600)}, 100, 600},
		"foreign frames in front":   {[][]byte{other(0, 20), part(0, 600)}, frames, 0},
		"foreign frames, a marker":  {[][]byte{other(0, 10), part(5, 300), marker, other(0, 9), part(309, 600)}, frames, 0},
		"few go on from the stream": {[][]byte{part(0, 400), other(400, 403), part(400, 600)}, frames, 0},
		"others end there in part":  {[][]byte{part(0, 200), marker, part(200, 590), other(580, 600), part(590, 600), part(3, 4)}, frames, 1},
		"foreign end with the last": {[][]byte{part(0, 20), part(10, 599), other(597, 600), part(599, 600)}, frames, 0},
		"both, then a repeat":       {[][]byte{part(0, 150), other(0, 10), part(160, 595), other(590, 600), part(595, 600), part(500, 520)}, frames, 20},
		"another format inside":     {[][]byte{part(0, 20), part(10, 300), flactest.Noise(175, 2, size, 8).Frame(300), part(300, 600)}, 300, 0},
		"others with a repeat":      {[][]byte{part(0, 300), other(0, 400), other(350, 600)}, 300, 650},
		"those after a marker":      {[][]byte{part(0, 500), marker, other(1, 550), other(540, 600)}, 500, 609},
		"foreign end before one":    {[][]byte{part(0, 20), other(5, 8), part(20, 595), other(590, 600), part(500, 600)}, frames, 0},
		"compared after a gap":      {[][]byte{part(0, 300), part(400, 500), marker, other(5, 8), part(503, 598), other(280, 600), part(598, 599), flactest.Damaged(made.Frames[599])}, frames, 0},
		"too many comparisons":      {[][]byte{part(0, 5), part(6, 330), slices.Concat(alike...), part(330, 600), other(5, 400)}, frames, 395},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, frames*size), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want*size, length, name)

		require.NoError(t, decoder.Seek(t.Context(), length), name)
		assert.Equal(t, test.after, len(play(decoder).samples)/(2*size), name)
	}
}

// TestLenCrowdedTotal checks that the length in STREAMINFO still shows the end of a stream when no stretch that is told
// apart ends there, or when others come after it. Seeks then find the frames that every one of the files holds.
func TestLenCrowdedTotal(t *testing.T) {
	t.Parallel()

	const frames, size = 900, 80

	made, foreign := flactest.FixedRecording(176, 2, frames, size), flactest.FixedRecording(177, 2, 1200, size).Frames
	other, repeat := foreign[5:], slices.Repeat(made.Frames[7:8], 130)
	short := flactest.FixedRecording(178, 2, 1200, size/2).Frames[901:]

	// strayed returns frames of the stream with the first two of another one among them. The first look at a few frames
	// passes over late ones.
	strayed := func(at int) [][]byte { return slices.Insert(thin(made.Frames, 280), at, foreign[:2]...) }

	for name, audio := range map[string][][]byte{
		"the last stretch has the end":  slices.Concat(thin(made.Frames, 255), made.Frames[800:], other),
		"the end comes after the last":  slices.Concat(thin(made.Frames, 280), made.Frames[850:], repeat),
		"shorter blocks after the end":  slices.Concat(thin(made.Frames, 280), made.Frames[850:], short),
		"an early foreign start":        slices.Concat(strayed(50), made.Frames[850:]),
		"an early foreign end":          slices.Concat(slices.Insert(thin(made.Frames, 280), 50, foreign[897:900]...), made.Frames[850:]),
		"a late one before a repeat":    slices.Concat(strayed(185), made.Frames[850:], repeat),
		"too many comparisons":          slices.Concat(made.Frames[:60], repeat, made.Frames[60:200], foreign[890:900], made.Frames[100:]),
		"foreign frames before the end": slices.Concat(thin(made.Frames, 200), made.Frames[600:650], foreign[1060:1070], made.Frames[650:], other),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, frames*size), slices.Concat(audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		require.Equal(t, int64(frames*size), length, name)

		reaches := func(each timeline.Part) bool { return each.High == decoder.walk.Position.Limit }
		assert.True(t, slices.ContainsFunc(decoder.walk.Parts, reaches), "%s, a part up to the end", name)

		for _, at := range []int{3, 63, 99, 597, 851, 860, 869, 878, 887, 896} {
			requireAt(t, decoder, made, int64(at*size+3), name)
		}
	}
}

// TestLenConfirmedEnd checks that foreign frames with higher numbers do not replace the end that the length in
// STREAMINFO confirms. The pages of an Ogg file show that the stream goes on after that end, here with some of its
// frames again.
func TestLenConfirmedEnd(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, info := flactest.FixedRecording(169, 2, frames, size).Frames, flactest.FixedInfo(size, frames*size)
	foreign := flactest.FixedRecording(170, 2, 910, size).Frames[900:]

	for name, audio := range map[string][][]byte{
		"before a repeat": slices.Concat(made, made[100:200], foreign, made[195:210]),
		"at the end":      slices.Concat(made, made[100:200], foreign),
	} {
		pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(info, audio...)

		decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(pages...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestLenMarkers checks that foreign markers do not hide the length in STREAMINFO when the file ends at that length.
func TestLenMarkers(t *testing.T) {
	t.Parallel()

	const frames, size = 300, 80

	made, foreign := flactest.FixedRecording(167, 2, frames, size), flactest.FixedRecording(168, 2, frames, size)

	part, other := made.Part, foreign.Part

	// lost are damaged frames, which leave their bytes in the file.
	lost := slices.Concat(flactest.Damaged(made.Frames[146]), flactest.Damaged(made.Frames[147]))

	// The metadata of the foreign stream can be large.
	padding := flactest.Block{Type: flactest.TypePadding, Last: true, Body: make([]byte, 100_000)}

	for _, marker := range [][]byte{flactest.FixedInfo(size, 0), flactest.FixedInfo(size, 0, padding)} {
		for name, audio := range map[string][][]byte{
			"it goes back, then a marker": {part(0, 82), other(82, 91), marker, part(82, 217), marker, part(217, 300)},
			"others before a marker":      {part(0, 98), marker, other(97, 98), part(98, 190), marker, part(190, 300)},
			"others after it":             {part(0, 58), marker, other(55, 57), part(58, 177), part(180, 300)},
			"others far from it":          {part(0, 95), marker, part(95, 235), other(236, 248), part(235, 300)},
			"only others before it":       {other(0, 20), marker, part(5, 300)},
			"one other before it":         {other(20, 21), marker, part(1, 300)},
			"others where no look goes":   {part(0, 20), marker, part(20, 290), other(290, 296), part(290, 300)},
			"others near the end":         {part(0, 146), marker, lost, part(148, 290), marker, other(288, 300), other(86, 97), part(290, 300)},
		} {
			decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, frames*size), slices.Concat(audio...)...)))
			require.NoError(t, err, name)

			length, _ := decoder.Len()
			assert.Equal(t, int64(frames*size), length, "%s, %d bytes of metadata", name, len(marker))
		}
	}
}

// TestLenConfirmed checks that no read looks for a repeat where the length in STREAMINFO ends. That is at the last
// frame or where another stream starts.
func TestLenConfirmed(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other := flactest.FixedRecording(140, 2, frames, size), flactest.FixedRecording(141, 2, frames, size)

	reads := func(total uint64, audio []byte) int {
		return readsOf(t, append(flactest.FixedInfo(size, total), audio...), 200)
	}

	// A step past the last frame would read the zeros after it once more.
	alone := append(made.From(0), make([]byte, 20<<10)...)
	fewest := reads(frames*size, alone)

	assert.Less(t, fewest, reads(0, alone)-100)
	assert.Less(t, reads(frames*size, append(made.From(0), other.From(0)...)), fewest)
	assert.Less(t, reads(frames*size, append(made.From(5), other.From(0)...)), fewest, "silence stands for the first frames")

	higher := slices.Concat(made.From(0), flactest.FixedInfo(size, 0), flactest.FixedRecording(184, 2, 700, size).From(650))
	assert.Less(t, reads(frames*size, higher), fewest, "the stream needs no frame after that length")
}

// TestLenOthersAtEnd checks that foreign frames can end at the length in STREAMINFO many times, although the stream is
// cut before it. Open compares each pair of stretches only once. The foreign frames near the start make it read every
// header.
func TestLenOthersAtEnd(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(186, 2, 598, size).Frames, flactest.FixedRecording(187, 2, 600, size).Frames
	audio := slices.Concat(made[:20], foreign[5:8], made[20:], slices.Repeat(foreign[590:], 30))

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, 600*size), slices.Concat(audio...)...)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(598*size), length)
}

// TestSurveyCompleted checks which stretch the length in STREAMINFO confirms.
func TestSurveyCompleted(t *testing.T) {
	t.Parallel()

	found := surveyOf([]int{0, 1, 0, 1, 2}, [2]int64{0, 50}, [2]int64{40, 100}, [2]int64{50, 100}, [2]int64{60, 100}, [2]int64{70, 90})
	assert.Nil(t, found.completed(), "without a length")

	found.within.Total = 95 * partBlock
	assert.Nil(t, found.completed(), "no frame ends there")

	found.within.Total = 100 * partBlock
	assert.Same(t, &found.stretches[3], found.completed(), "the last one")

	found.origins[1].foreign = true
	assert.Same(t, &found.stretches[2], found.completed(), "the last one that is not foreign")

	// The last block of a stream can be shorter than its number counts.
	found.within.Total = 90*partBlock - 50
	found.stretches[4].end.Sample -= 50
	assert.Same(t, &found.stretches[4], found.completed(), "after a short block")

	found = surveyOf([]int{0, 1, 2}, [2]int64{0, 50}, [2]int64{10, 90}, [2]int64{90, 100})
	found.within.Total = 90 * partBlock
	assert.Nil(t, found.completed(), "the numbers go on")

	// The first stretch does not end at the length, and the frames of all others but the third differ from its own.
	for name, test := range map[string]struct {
		ranges [][2]int64
		want   int
	}{
		"frames that the stream lacks": {[][2]int64{{0, 50}, {10, 20}, {50, 60}, {70, 100}}, 3},
		"frames that it has had":       {[][2]int64{{0, 50}, {10, 20}, {50, 80}, {55, 100}}, -1},
		"frames below the first ones":  {[][2]int64{{30, 60}, {0, 100}}, 1},
		"few frames before them":       {[][2]int64{{0, 15}, {10, 100}}, 1},
		"too many in their place":      {[][2]int64{{0, 35}, {10, 100}}, -1},
		"few in their place":           {[][2]int64{{0, 80}, {75, 100}}, 1},
		"the last of two":              {[][2]int64{{0, 10}, {5, 100}, {40, 50}, {20, 100}}, 3},
		"too many before one repeated": {[][2]int64{{0, 35}, {10, 100}, {40, 45}, {10, 100}}, -1},
		"that, repeated in part":       {[][2]int64{{0, 40}, {10, 60}, {40, 41}, {20, 100}}, -1},
		"it goes on past the length":   {[][2]int64{{0, 10}, {5, 100}, {10, 12}, {90, 120}}, 1},
		"the stream goes past it":      {[][2]int64{{0, 104}, {50, 100}}, 1},
		"it does, and they start low":  {[][2]int64{{0, 104}, {49, 100}}, -1},
		"it does, the first ones do":   {[][2]int64{{0, 104}, {10, 20}, {20, 22}, {60, 100}}, -1},
		"too many, then more of its":   {[][2]int64{{0, 35}, {10, 100}, {40, 41}, {100, 300}}, -1},
		"few, then many in its place":  {[][2]int64{{0, 15}, {10, 100}, {20, 80}}, 1},
	} {
		found = surveyOf([]int{0, 1, 0, 1}[:len(test.ranges)], test.ranges...)
		found.within.Total, found.origins[1].foreign = 100*partBlock, true

		if test.want < 0 {
			assert.Nil(t, found.completed(), name)
		} else {
			assert.Same(t, &found.stretches[test.want], found.completed(), name)
		}
	}

	found = surveyOf([]int{0, 1, 2, 1}, [2]int64{0, 10}, [2]int64{5, 20}, [2]int64{15, 90}, [2]int64{15, 100})
	found.within.Total, found.origins[1].foreign = 100*partBlock, true
	assert.Same(t, &found.stretches[3], found.completed(), "many from an origin that came later")

	found = surveyOf([]int{0, 1, 2}, [2]int64{0, 100}, [2]int64{100, 120}, [2]int64{95, 100})
	found.within.Total, found.origins[2].foreign = 100*partBlock, true
	assert.Nil(t, found.completed(), "the numbers go on, and foreign frames end there")

	found = surveyOf([]int{0, 1, 1}, [2]int64{0, 24}, [2]int64{0, 12}, [2]int64{0, 100})
	found.within.Total, found.origins[1].foreign = 100*partBlock, true
	assert.Same(t, &found.stretches[2], found.completed(), "the frames of a repeat count once")

	found = surveyOf([]int{0, 1}, [2]int64{0, 15}, [2]int64{0, 100})
	found.within.Total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Nil(t, found.completed(), "another stream after a marker")

	found = surveyOf([]int{0, 1}, [2]int64{0, 15}, [2]int64{10, 100})
	found.within.Total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Same(t, &found.stretches[1], found.completed(), "no other stream starts with that number")

	found = surveyOf([]int{0, 1, 2}, [2]int64{0, 15}, [2]int64{0, 10}, [2]int64{0, 100})
	found.within.Total, found.origins[2].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Nil(t, found.completed(), "foreign frames come between the two")

	found = surveyOf([]int{0, 1, 0, 1}, [2]int64{0, 50}, [2]int64{0, 20}, [2]int64{50, 60}, [2]int64{70, 100})
	found.within.Total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Same(t, &found.stretches[3], found.completed(), "the stream goes on after the marker")

	found.stretches[2].marked = true
	assert.Same(t, &found.stretches[3], found.completed(), "a marker after the first frames of that origin")
}

// TestSurveyStops checks whether the stream ends with foreign frames when another stretch comes after them.
func TestSurveyStops(t *testing.T) {
	t.Parallel()

	found := surveyOf([]int{0, 1}, [2]int64{0, 11}, [2]int64{90, 100})
	found.within.Total, found.origins[1].foreign, found.stretches[1].foreign = 100*partBlock, true, true

	stops := func(number int64) bool {
		next := rowOf(found.stretches[1].end.Offset, 80, numbered(number, 80, false))

		return found.stops(&next)
	}

	for _, found.stretches[1].marked = range []bool{false, true} {
		assert.True(t, stops(5), "a frame that the stream has had")
		assert.False(t, stops(11), "the next one")
		assert.Equal(t, found.stretches[1].marked, stops(20), "one after a gap, which can start another stream after a marker")
		assert.Equal(t, found.stretches[1].marked, stops(80), "one after a gap with too few bytes")
	}

	found.within.Total = 90 * partBlock
	assert.False(t, stops(5), "no frame ends there")
}

// TestSurveyExceeds checks whether the last stretch goes past the length in STREAMINFO, which is that of 90 frames,
// although the stream does not reach it.
func TestSurveyExceeds(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		ranges [][2]int64
		want   bool
	}{
		"past the length":           {[][2]int64{{0, 50}, {60, 91}}, true},
		"up to the length":          {[][2]int64{{0, 50}, {60, 90}}, false},
		"the stream goes past it":   {[][2]int64{{0, 90}, {60, 200}}, false},
		"after a few foreign ones":  {[][2]int64{{5, 10}, {80, 100}}, false},
		"after too many":            {[][2]int64{{5, 10}, {81, 100}}, true},
		"after few, then too many":  {[][2]int64{{5, 10}, {10, 60}, {60, 200}}, true},
		"many frames from number 0": {[][2]int64{{0, 5}, {80, 100}}, true},
	} {
		found := surveyOf([]int{0, 1, 2}[:len(test.ranges)], test.ranges...)
		found.within.Total = 90 * partBlock

		assert.Equal(t, test.want, found.exceeds(len(test.ranges)-1), name)
	}
}
