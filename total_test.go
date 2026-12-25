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
)

// TestLenTotal checks which frames end a stream whose length is in STREAMINFO. Foreign ones can also end there or start at
// 0, and the stream itself can look foreign where such frames come first.
func TestLenTotal(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, foreign := fixedStream(167, 2, frames, size), fixedStream(168, 2, 910, size)

	part := func(from, to int) []byte { return slices.Concat(made.frames[from:to]...) }

	other := func(from, to int) []byte { return slices.Concat(foreign.frames[from:to]...) }

	// marker is the start of another stream.
	marker := fixedInfo(size, 0)

	// counted is another stream of the same length, whose numbers count samples.
	counted := make([][]byte, 0, frames)
	for number := range uint64(frames) {
		counted = append(counted, noise(170<<32+number, 2, size, 16).frame(number*size))
	}

	// Only the header of the last frame shows that the one before it is missing.
	lost := append(make([]byte, len(made.frames[598])), damaged(made.frames[599])...)

	// The first of these frames can look like the last one of the stream, since it is shorter.
	short := fixedStream(169, 2, 661, size/2).from(601)

	// Foreign frames with the same number need so many comparisons that none is left for the frames after them.
	alike := make([][]byte, 0, 20)
	for seed := range uint64(cap(alike)) {
		alike = append(alike, noise(174<<32+seed, 2, size, 16).frame(40))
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
		"foreign and damaged end":   {[][]byte{part(0, 150), other(590, 600), part(160, 599), damaged(made.frames[599])}, frames, 0},
		"other numbers end there":   {[][]byte{part(0, 300), slices.Concat(counted[590:]...), part(295, 600)}, frames, 0},
		"a damaged end inside":      {[][]byte{part(0, 300), other(0, 60), part(300, 598), lost, other(0, 500)}, frames, 500},
		"others and a damaged end":  {[][]byte{part(0, 100), other(0, 5), part(105, 598), lost, part(102, 103)}, frames, 1},
		"few with other numbers":    {[][]byte{slices.Concat(counted[:20]...), part(0, 600)}, 20, 600},
		"one of that size at a cut": {[][]byte{part(0, 200), other(0, 600)}, 200, 600},
		"one of that size after it": {[][]byte{part(0, 250), part(260, 600), other(450, 600)}, frames, 150},
		"after a damaged end":       {[][]byte{part(0, 300), part(310, 598), lost, other(200, 600)}, frames, 400},
		"after two such places":     {[][]byte{part(0, 300), other(0, 7), part(300, 598), lost, other(0, 600)}, frames, 600},
		"shorter blocks after it":   {[][]byte{part(0, 600), short}, frames, 31},
		"damaged last frame":        {[][]byte{part(0, 400), part(0, 599), damaged(made.frames[599])}, frames, 0},
		"many starts after a cut":   {[][]byte{part(0, 200), bytes.Repeat(other(0, 2), 300), other(400, 410)}, 200, 660},
		"a damaged start and a cut": {[][]byte{damaged(made.frames[0]), part(1, 300), other(0, 600)}, 300, 600},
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
		"foreign end with the last": {[][]byte{part(0, 20), part(10, 599), other(597, 600), part(599, 600)}, frames, 0},
		"both, then a repeat":       {[][]byte{part(0, 150), other(0, 10), part(160, 595), other(590, 600), part(595, 600), part(500, 520)}, frames, 20},
		"another format inside":     {[][]byte{part(0, 20), part(10, 300), noise(175, 2, size, 8).frame(300), part(300, 600)}, 300, 0},
		"too many comparisons":      {[][]byte{part(0, 5), part(6, 330), slices.Concat(alike...), part(330, 600), other(5, 400)}, frames, 395},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, frames*size), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want*size, length, name)

		require.NoError(t, decoder.Seek(t.Context(), length), name)
		assert.Equal(t, test.after, len(play(t, decoder).samples)/(2*size), name)
	}
}

// TestLenCrowdedTotal checks that the length in STREAMINFO still shows the end of a stream when no stretch that is told
// apart ends there, or when others come after it. Seeks then find the frames before that end.
func TestLenCrowdedTotal(t *testing.T) {
	t.Parallel()

	const frames, size = 900, 80

	made, foreign := fixedStream(176, 2, frames, size), fixedStream(177, 2, 1200, size).frames
	other, repeat := foreign[5:], slices.Repeat(made.frames[7:8], 130)
	short := fixedStream(178, 2, 1200, size/2).frames[901:]

	// strayed returns frames of the stream with the first two of another one among them. The first look at a few frames
	// passes over late ones.
	strayed := func(at int) [][]byte { return slices.Insert(thin(made.frames, 280), at, foreign[:2]...) }

	for name, audio := range map[string][][]byte{
		"the last stretch has the end":  slices.Concat(thin(made.frames, 255), made.frames[800:], other),
		"the end comes after the last":  slices.Concat(thin(made.frames, 280), made.frames[850:], repeat),
		"shorter blocks after the end":  slices.Concat(thin(made.frames, 280), made.frames[850:], short),
		"an early foreign start":        slices.Concat(strayed(50), made.frames[850:]),
		"an early foreign end":          slices.Concat(slices.Insert(thin(made.frames, 280), 50, foreign[897:900]...), made.frames[850:]),
		"a late one before a repeat":    slices.Concat(strayed(185), made.frames[850:], repeat),
		"foreign frames before the end": slices.Concat(thin(made.frames, 200), made.frames[600:650], foreign[1060:1070], made.frames[650:], other),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, frames*size), slices.Concat(audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		require.Equal(t, int64(frames*size), length, name)

		reaches := func(each part) bool { return each.high == decoder.limit }
		assert.True(t, slices.ContainsFunc(decoder.parts, reaches), "%s, a part up to the end", name)

		for at := 851; at < frames; at += 9 {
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

	made, info := fixedStream(169, 2, frames, size).frames, fixedInfo(size, frames*size)
	foreign := fixedStream(170, 2, 910, size).frames[900:]

	for name, audio := range map[string][][]byte{
		"before a repeat": slices.Concat(made, made[100:200], foreign, made[195:210]),
		"at the end":      slices.Concat(made, made[100:200], foreign),
	} {
		pages := flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(info, audio...)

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

	made, foreign := fixedStream(167, 2, frames, size), fixedStream(168, 2, frames, size)

	part := func(from, to int) []byte { return slices.Concat(made.frames[from:to]...) }

	other := func(from, to int) []byte { return slices.Concat(foreign.frames[from:to]...) }

	// lost are damaged frames, which leave their bytes in the file.
	lost := slices.Concat(damaged(made.frames[146]), damaged(made.frames[147]))

	// The metadata of the foreign stream can be large.
	padding := flactest.Block{Type: flactest.TypePadding, Last: true, Body: make([]byte, 100_000)}

	for _, marker := range [][]byte{fixedInfo(size, 0), fixedInfo(size, 0, padding)} {
		for name, audio := range map[string][][]byte{
			"it goes back, then a marker": {part(0, 82), other(82, 91), marker, part(82, 217), marker, part(217, 300)},
			"others before a marker":      {part(0, 98), marker, other(97, 98), part(98, 190), marker, part(190, 300)},
			"others after it":             {part(0, 58), marker, other(55, 57), part(58, 177), part(180, 300)},
			"others far from it":          {part(0, 95), marker, part(95, 235), other(236, 248), part(235, 300)},
			"only others before it":       {other(0, 20), marker, part(5, 300)},
			"one other before it":         {other(20, 21), marker, part(1, 300)},
			"others near the end":         {part(0, 146), marker, lost, part(148, 290), marker, other(288, 300), other(86, 97), part(290, 300)},
		} {
			decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, frames*size), slices.Concat(audio...)...)))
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

	made, other := fixedStream(140, 2, frames, size), fixedStream(141, 2, frames, size)

	reads := func(total uint64, audio []byte) int {
		return readsOf(t, append(fixedInfo(size, total), audio...), 200)
	}

	// A step past the last frame would read the zeros after it once more.
	alone := append(made.from(0), make([]byte, 20<<10)...)
	fewest := reads(frames*size, alone)

	assert.Less(t, fewest, reads(0, alone)-100)
	assert.Less(t, reads(frames*size, append(made.from(0), other.from(0)...)), fewest)
	assert.Less(t, reads(frames*size, append(made.from(5), other.from(0)...)), fewest, "silence stands for the first frames")

	higher := slices.Concat(made.from(0), fixedInfo(size, 0), fixedStream(184, 2, 700, size).from(650))
	assert.Less(t, reads(frames*size, higher), fewest, "the stream needs no frame after that length")
}

// TestLenCutOnce checks that Open reads every header only once when a marker shows the end of a cut stream.
func TestLenCutOnce(t *testing.T) {
	t.Parallel()

	const size, read = 80, 200

	made, other := fixedStream(179, 2, 500, size), fixedStream(180, 2, 50, size)
	file := slices.Concat(fixedInfo(size, 600*size), made.from(0), fixedInfo(size, 0), other.from(0))

	// The looks at a few frames before and after that one need no more than twice as many reads.
	assert.Less(t, readsOf(t, file, read), 3*len(file)/read)
}

// TestLenCutFormat checks that Open does not read every header when a stream of another format comes after a cut one,
// with its marker or without.
func TestLenCutFormat(t *testing.T) {
	t.Parallel()

	const size, read = 80, 200

	start := append(fixedInfo(size, 600*size), fixedStream(181, 2, 500, size).from(0)...)
	audio, marker := fixedStream(182, 1, 300, size).from(0), fixedInfo(size, 0)

	// The marker itself takes a read or two more.
	fewest := readsOf(t, slices.Concat(start, audio), read)
	assert.Less(t, readsOf(t, slices.Concat(start, marker, audio), read), fewest+20)
}

// TestLenLateMarker checks that a marker so close to the end of the file that no STREAMINFO fits after it does not hide
// the last frame. The foreign frames make Open read every header.
func TestLenLateMarker(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 4

	made, foreign := fixedStream(183, 2, frames, size), fixedStream(185, 2, frames, size)
	marker := fixedInfo(size, 0)[:8]

	require.Less(t, len(marker)+len(made.frames[frames-1]), startSize)

	for name, whole := range map[string]int{"between two frames": frames - 1, "in place of a frame": frames - 2} {
		audio := slices.Concat(made.frames[:300], foreign.frames[300:303], made.frames[302:whole], [][]byte{marker, made.frames[frames-1]})
		file := append(fixedInfo(size, frames*size), slices.Concat(audio...)...)

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestSurveyCompleted checks which stretch the length in STREAMINFO confirms.
func TestSurveyCompleted(t *testing.T) {
	t.Parallel()

	found := surveyOf([]int{0, 1, 0, 1, 2}, [2]int64{0, 50}, [2]int64{40, 100}, [2]int64{50, 100}, [2]int64{60, 100}, [2]int64{70, 90})
	assert.Nil(t, found.completed(), "without a length")

	found.total = 95 * partBlock
	assert.Nil(t, found.completed(), "no frame ends there")

	found.total = 100 * partBlock
	assert.Same(t, &found.stretches[3], found.completed(), "the last one")

	found.origins[1].foreign = true
	assert.Same(t, &found.stretches[2], found.completed(), "the last one that is not foreign")

	// The last block of a stream can be shorter than its number counts.
	found.total = 90*partBlock - 50
	found.stretches[4].end.sample -= 50
	assert.Same(t, &found.stretches[4], found.completed(), "after a short block")

	found = surveyOf([]int{0, 1, 2}, [2]int64{0, 50}, [2]int64{10, 90}, [2]int64{90, 100})
	found.total = 90 * partBlock
	assert.Nil(t, found.completed(), "the numbers go on")

	// The first stretch does not end at the length, and the frames of all others but the third differ from its own.
	for name, test := range map[string]struct {
		ranges [][2]int64
		want   int
	}{
		"frames that the stream lacks": {[][2]int64{{0, 50}, {10, 20}, {50, 60}, {70, 100}}, 3},
		"frames that it has had":       {[][2]int64{{0, 50}, {10, 20}, {50, 60}, {55, 100}}, -1},
		"frames below the first ones":  {[][2]int64{{30, 60}, {0, 100}}, 1},
		"few frames before them":       {[][2]int64{{0, 15}, {10, 100}}, 1},
		"too many before them":         {[][2]int64{{0, 25}, {10, 100}}, -1},
		"the last of two":              {[][2]int64{{0, 10}, {5, 100}, {40, 50}, {20, 100}}, 3},
		"too many before one repeated": {[][2]int64{{0, 25}, {10, 100}, {40, 45}, {10, 100}}, -1},
	} {
		found = surveyOf([]int{0, 1, 0, 1}[:len(test.ranges)], test.ranges...)
		found.total, found.origins[1].foreign = 100*partBlock, true

		if test.want < 0 {
			assert.Nil(t, found.completed(), name)
		} else {
			assert.Same(t, &found.stretches[test.want], found.completed(), name)
		}
	}

	found = surveyOf([]int{0, 1}, [2]int64{0, 15}, [2]int64{0, 100})
	found.total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Nil(t, found.completed(), "another stream after a marker")

	found = surveyOf([]int{0, 1}, [2]int64{0, 15}, [2]int64{10, 100})
	found.total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Same(t, &found.stretches[1], found.completed(), "no other stream starts with that number")

	found = surveyOf([]int{0, 1, 2}, [2]int64{0, 15}, [2]int64{0, 10}, [2]int64{0, 100})
	found.total, found.origins[2].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Nil(t, found.completed(), "foreign frames come between the two")

	found = surveyOf([]int{0, 1, 0, 1}, [2]int64{0, 50}, [2]int64{0, 20}, [2]int64{50, 60}, [2]int64{70, 100})
	found.total, found.origins[1].foreign, found.stretches[0].marked = 100*partBlock, true, true
	assert.Same(t, &found.stretches[3], found.completed(), "the stream goes on after the marker")

	found.stretches[2].marked = true
	assert.Same(t, &found.stretches[3], found.completed(), "a marker after the first frames of that origin")
}
