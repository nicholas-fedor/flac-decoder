// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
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
)

// TestLenPast checks the length when frames come after the length in STREAMINFO. Those of another stream can go on from
// the numbers of the first one, or lack so many that the numbers only go up. Seeks then stay in the first one.
func TestLenPast(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign, last := flactest.FixedRecording(171, 2, 600, size), flactest.FixedRecording(172, 2, 1300, size), flactest.FixedRecording(188, 2, 700, size)

	part, other, third := made.Part, foreign.Part, last.Part

	marker, mono := flactest.FixedInfo(size, 0), flactest.Noise(191, 1, size, 16).Frame(0)

	// want is the length in frames.
	for name, test := range map[string]struct {
		audio [][]byte
		// total is the number of frames by the length in STREAMINFO.
		total uint64
		want  int64
	}{
		"others after a gap":             {[][]byte{part(0, 600), other(620, 900)}, 600, 600},
		"foreign ones before it all":     {[][]byte{other(0, 10), part(0, 600), marker, other(600, 900)}, 600, 600},
		"foreign ones across a break":    {[][]byte{other(500, 510), part(0, 300), third(295, 400), part(300, 600)}, 600, 600},
		"others after a marker":          {[][]byte{part(0, 600), marker, other(700, 900)}, 600, 600},
		"they go on after it":            {[][]byte{part(0, 600), marker, other(600, 900)}, 600, 600},
		"a few of them":                  {[][]byte{part(0, 600), other(900, 910)}, 600, 600},
		"one of them":                    {[][]byte{part(0, 600), other(900, 901)}, 600, 600},
		"without the last frame":         {[][]byte{part(0, 599), other(900, 910)}, 600, 599},
		"with a damaged last frame":      {[][]byte{part(0, 599), flactest.Damaged(made.Frames[599]), other(900, 910)}, 600, 600},
		"after a cut":                    {[][]byte{part(0, 300), other(700, 900)}, 600, 300},
		"across the length":              {[][]byte{part(0, 100), other(200, 650)}, 600, 100},
		"after a cut and a marker":       {[][]byte{part(0, 100), marker, other(200, 650)}, 600, 100},
		"they go on after both":          {[][]byte{part(0, 100), marker, other(100, 650)}, 600, 100},
		"after both, a step back":        {[][]byte{part(0, 100), marker, other(100, 650), other(640, 700)}, 600, 100},
		"both, with a repeat":            {[][]byte{part(0, 300), part(200, 300), other(290, 310), marker, other(0, 500)}, 600, 300},
		"both, with a repeat and a gap":  {[][]byte{part(0, 100), part(200, 300), part(250, 300), other(50, 60), marker, other(0, 700)}, 600, 300},
		"foreign ones after a marker":    {[][]byte{part(0, 100), marker, other(100, 650), part(100, 600)}, 600, 600},
		"those at the end":               {[][]byte{part(0, 595), marker, other(595, 605), part(595, 600), part(3, 4)}, 600, 600},
		"both, with foreign ones":        {[][]byte{part(0, 50), other(0, 9), part(59, 300), marker, other(300, 700)}, 600, 300},
		"both, with a foreign marker":    {[][]byte{part(0, 50), marker, other(0, 9), part(59, 300), marker, other(310, 700)}, 600, 300},
		"foreign ones inside a cut":      {[][]byte{part(0, 300), other(900, 910), part(310, 590)}, 600, 590},
		"foreign ones, a step back":      {[][]byte{part(0, 300), other(0, 5), part(298, 590)}, 600, 590},
		"foreign ones and a gap":         {[][]byte{part(0, 300), other(900, 910), part(340, 590)}, 600, 590},
		"foreign ones, then a repeat":    {[][]byte{part(0, 590), other(900, 910), part(100, 200)}, 600, 590},
		"foreign ones and a marker":      {[][]byte{part(0, 300), marker, other(0, 10), part(310, 590), part(20, 30)}, 600, 590},
		"foreign ones at both":           {[][]byte{part(0, 300), other(900, 910), marker, other(0, 700)}, 600, 300},
		"foreign pieces, one at the end": {[][]byte{part(0, 300), other(580, 590), part(310, 595), other(590, 600), part(595, 600)}, 600, 600},
		"higher ones after a marker":     {[][]byte{part(0, 60), marker, other(70, 90)}, 600, 60},
		"that, foreign ones first":       {[][]byte{other(2, 8), part(200, 600)}, 300, 600},
		"after a lost start":             {[][]byte{part(5, 100), other(200, 300)}, 250, 100},
		"one before it, a third stream":  {[][]byte{other(0, 1), part(0, 600), marker, third(20, 600)}, 600, 600},
		"those, then a damaged repeat":   {[][]byte{other(0, 20), part(5, 599), part(500, 598), flactest.Damaged(made.Frames[598]), flactest.Damaged(made.Frames[599])}, 600, 600},
		"those, and more past it":        {[][]byte{other(0, 10), part(0, 600), third(300, 310), other(605, 650)}, 600, 600},
		"those, and a repeat past it":    {[][]byte{other(2, 12), part(200, 590), part(580, 600)}, 300, 600},
		"after a cut without a start":    {[][]byte{part(2, 5), part(10, 500), marker, other(450, 600)}, 550, 500},
		"after a cut with a gap":         {[][]byte{part(0, 45), part(47, 407), marker, other(211, 455)}, 500, 407},
		"a foreign marker after a gap":   {[][]byte{part(0, 45), part(47, 300), marker, part(300, 600), third(0, 200)}, 900, 600},
		"foreign ones after a gap":       {[][]byte{part(0, 45), part(47, 300), other(0, 3), part(303, 600), third(0, 200)}, 900, 600},
		"after a repeat and a marker":    {[][]byte{part(0, 144), part(10, 40), marker, other(41, 248)}, 300, 144},
		"after damage and a marker":      {[][]byte{part(5, 100), make([]byte, len(part(100, 200))), marker, other(200, 300)}, 250, 100},
		"a marker after a few, too low":  {[][]byte{part(5, 10), marker, part(10, 600)}, 300, 600},
		"after a repeat, near the end":   {[][]byte{part(0, 100), part(50, 597), other(598, 604), part(597, 600)}, 600, 600},
		"a look that ends early":         {[][]byte{part(0, 600), marker, other(600, 635), third(519, 661), mono, other(311, 600)}, 600, 600},
		"one of a third stream":          {[][]byte{part(0, 400), marker, other(0, 300), third(439, 440), other(301, 745)}, 700, 400},
		"a third stream":                 {[][]byte{part(0, 400), marker, other(0, 136), marker, third(565, 591)}, 700, 400},
		"a third one, length too low":    {[][]byte{part(0, 400), marker, other(0, 800), marker, third(668, 674)}, 300, 400},
		"a length that is too low":       {[][]byte{part(0, 600)}, 300, 600},
		"that, and a foreign marker":     {[][]byte{part(0, 400), marker, part(400, 600), part(2, 3)}, 300, 600},
		"that, foreign ones, a marker":   {[][]byte{part(0, 218), marker, other(210, 260), part(268, 600)}, 196, 600},
		"that, a stream that ends there": {[][]byte{part(0, 600), other(0, 300)}, 300, 600},
		"that, and foreign ones":         {[][]byte{part(0, 200), other(900, 910), part(210, 600)}, 300, 600},
		"that, and a gap in its place":   {[][]byte{part(0, 295), make([]byte, len(part(295, 310))), part(310, 600), part(2, 3)}, 300, 600},
		"that, before the first frame":   {[][]byte{part(400, 600)}, 300, 600},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker := checkLength(t, append(flactest.FixedInfo(size, test.total*size), slices.Concat(test.audio...)...), test.want*size)

			// Each of these frames is there in every file. Those with a length that is too low can lack the early ones.
			early := int64(40)
			if test.total < uint64(test.want) {
				early = test.want - 100
			}

			for _, at := range []int64{early, test.want - 5} {
				requireAt(t, walker, made, at*size+3, "after Measure")
			}
		})
	}
}

// TestLenPastBlocks checks the length when frames with shorter blocks go on from the numbers of the stream. The first of
// them looks like the last block of the stream.
func TestLenPastBlocks(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, foreign := flactest.FixedRecording(198, 2, frames, size), flactest.FixedRecording(199, 2, 700, 64).Frames

	// Each case has the frames of a file.
	for name, audio := range map[string][][]byte{
		"late foreign frames":  slices.Concat(made.Frames[:450], foreign[450:650], made.Frames[450:]),
		"early foreign frames": slices.Concat(made.Frames[:210], foreign[210:690], made.Frames[210:]),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker := checkLength(t, append(flactest.FixedInfo(size, frames*size), slices.Concat(audio...)...), frames*size)

			requireAt(t, walker, made, 209*size+3, "after Measure")
			requireAt(t, walker, made, 598*size+3, "after Measure")
		})
	}
}

// TestLenPastFragment checks the length of a cut Ogg file with foreign frames in a damaged page and after its end. Those
// in the page go past the length in STREAMINFO, but the stream goes on after them, so they do not make it wrong.
func TestLenPastFragment(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(200, 2, 400, size).Frames, flactest.FixedRecording(201, 2, 700, size).Frames
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, 400*size), made...)
	file := slices.Concat(pages...)

	copy(file[bytes.Index(file, made[170][:100]):], slices.Concat(foreign[459:462]...))

	file = slices.Concat(file[:bytes.Index(file, made[289][:100])], slices.Concat(foreign[523:640]...))

	checkLength(t, file, 289*size)
}

// TestLenPastCompared checks that the comparisons before a cut take nothing from those after it. Each of 70 foreign
// frames is compared with the stream both times.
func TestLenPastCompared(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(174, 2, 560, size).Frames, flactest.FixedRecording(175, 2, 700, size).Frames

	audio := make([][]byte, 0, 2*len(made))

	for at := 0; at < len(made); at += 8 {
		audio = append(audio, made[at:at+8]...)
		audio = append(audio, foreign[at+2])
	}

	audio = append(audio, flactest.FixedInfo(size, 0))
	audio = append(audio, foreign[560:]...)

	checkLength(t, append(flactest.FixedInfo(size, 600*size), slices.Concat(audio...)...), 560*size)
}

// TestLenPastPages checks that frames after the length in STREAMINFO belong to the stream when the pages of an Ogg file
// show it. That length then counts as unknown. A marker inside those pages starts no other stream.
func TestLenPastPages(t *testing.T) {
	t.Parallel()

	const size = 80

	made, marker := flactest.FixedRecording(173, 2, 650, size).Frames, [][]byte{flactest.FixedInfo(size, 7)}

	// The length is that of all 650 frames in each case.
	for name, test := range map[string]struct {
		audio [][]byte
		// total is the number of frames by the length in STREAMINFO.
		total uint64
	}{
		"a gap":                  {slices.Concat(made[:100], made[200:]), 600},
		"a gap and a repeat":     {slices.Concat(made[:100], made[200:], made[3:4]), 600},
		"a gap at that length":   {slices.Concat(made[:300], made[302:]), 300},
		"a marker":               {slices.Concat(made[:310], marker, made[310:]), 600},
		"a marker and a repeat":  {slices.Concat(made[:310], marker, made[310:], made[3:4]), 600},
		"a marker near the end":  {slices.Concat(made[:620], marker, made[620:]), 600},
		"that, without a length": {slices.Concat(made[:620], marker, made[620:]), 0},
		"no frame past it":       {made, 650},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, test.total*size), test.audio...)

			walker := checkLength(t, slices.Concat(pages...), 650*size)
			assert.Equal(t, test.total == 650, walker.Position.Total > 0)
		})
	}
}

// TestLenBrokenLink checks the length when the CRC of some pages is wrong. Such a page joins no other link and starts
// none. It can also claim bytes that belong to another stream.
func TestLenBrokenLink(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(194, 2, 600, size).Frames, flactest.FixedRecording(195, 2, 500, size).Frames

	pages := func(serial uint32, segments int, frames ...[]byte) [][]byte {
		return flactest.OggStream{Segments: segments, Serial: serial}.Pages(flactest.FixedInfo(size, 0), frames...)
	}

	whole, cut := pages(flactest.FLACSerial, 20, made[:300]...), pages(flactest.FLACSerial, 255, made[:300]...)[:2]
	stray := pages(flactest.LaterSerial, 20, foreign[0])[0]

	// Eleven whole frames and a part of the next one are left.
	cut[1] = slices.Clip(slices.Concat(cut[1][:282], slices.Concat(made[:11]...), made[11][:100]))

	// want is the length in frames.
	for name, test := range map[string]struct {
		pages [][]byte
		// from and to are the indexes of the first damaged page and of the one after the last.
		from, to int
		want     int64
	}{
		"around a new link":       {slices.Concat(pages(flactest.FLACSerial, 20, made[:8]...), pages(flactest.LaterSerial, 20, foreign[:24]...)), 1, 4, 8},
		"a first one inside":      {slices.Insert(whole, 2, stray), 2, 3, 300},
		"cut before another file": {append(cut, flactest.FixedInfo(size, 0), slices.Concat(foreign[:60]...)), 0, 0, 12},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, page := range test.pages[test.from:test.to] {
				page[22] ^= 1
			}

			checkLength(t, slices.Concat(test.pages...), test.want*size)
		})
	}
}

// TestPositionPast checks the position after a stream whose end only a look at every header shows. Foreign frames that
// start at number 0 can have blocks of another size, which the numbers after them do not count.
func TestPositionPast(t *testing.T) {
	t.Parallel()

	const size = 80

	made, foreign := flactest.FixedRecording(196, 2, 600, size).Frames, flactest.FixedRecording(197, 2, 10, 48).Frames

	// want is the position at the end in frames, and err is how the stream ends.
	for name, test := range map[string]struct {
		audio [][]byte
		// total is the number of frames by the length in STREAMINFO.
		total uint64
		want  int64
		err   error
	}{
		"foreign frames":             {slices.Concat(made[:300], foreign, made[310:]), 900, 600, io.ErrUnexpectedEOF},
		"a right length":             {slices.Concat(made[:300], foreign, made[310:]), 600, 600, io.EOF},
		"a copy and a damaged frame": {slices.Concat(made[:400], made[:400], [][]byte{flactest.Damaged(made[400])}), 900, 401, io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, test.total*size), slices.Concat(test.audio...)...)))
			require.NoError(t, err)

			require.ErrorIs(t, play(walker).end, test.err)
			assert.Equal(t, test.want*size, walker.Index())
		})
	}
}

// TestLenQuietStarts checks the length of a cut stream before two others when all three start with the same silence. The
// frames that are compared then show no difference.
func TestLenQuietStarts(t *testing.T) {
	t.Parallel()

	const size = 80

	track := func(seed uint64, frames int) []byte { return quietStream(seed, maxCompared+2, frames, size).From(0) }

	// Each case has what comes before the second stream and the third one.
	for name, marker := range map[string][]byte{"marked": flactest.FixedInfo(size, 0), "unmarked": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(flactest.FixedInfo(size, 700*size), track(171, 400), marker, track(172, 800), marker, track(188, 850))

			checkLength(t, file, 400*size)
		})
	}
}

// TestLenCutOnce checks that Measure reads every header only once when a marker shows the end of a cut stream.
func TestLenCutOnce(t *testing.T) {
	t.Parallel()

	const size, read = 80, 200

	made, other := flactest.FixedRecording(179, 2, 500, size), flactest.FixedRecording(180, 2, 50, size)
	file := slices.Concat(flactest.FixedInfo(size, 600*size), made.From(0), flactest.FixedInfo(size, 0), other.From(0))

	// The looks at a few frames before and after that one need no more than twice as many reads.
	assert.Less(t, readsOf(t, file, read), 3*len(file)/read)
}

// TestSurveyContinues checks whether a stream goes on after the second stretch of a file. The frames of the other origin
// differ from its own.
func TestSurveyContinues(t *testing.T) {
	t.Parallel()

	// ranges are the first number of each stretch and the one after its last.
	for name, test := range map[string]struct {
		origins []int
		ranges  [][2]int64
		// marked is the index of a stretch with a marker after it.
		marked int
		want   bool
	}{
		"nothing after it":          {[]int{0, 1}, [][2]int64{{0, 50}, {0, 5}}, 1, false},
		"only foreign frames":       {[]int{0, 1, 1}, [][2]int64{{0, 50}, {0, 5}, {50, 60}}, 1, false},
		"only frames that it has":   {[]int{0, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {40, 50}}, 1, false},
		"the next frames":           {[]int{0, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {50, 60}}, 1, true},
		"higher foreign ones first": {[]int{0, 1, 0}, [][2]int64{{0, 50}, {70, 90}, {50, 60}}, 1, true},
		"a step back":               {[]int{0, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {40, 60}}, 1, true},
		"its first frame":           {[]int{0, 1, 0, 0}, [][2]int64{{0, 50}, {0, 5}, {0, 60}, {60, 70}}, 1, false},
		"frames after a repeat":     {[]int{0, 1, 0, 0}, [][2]int64{{0, 50}, {0, 5}, {0, 10}, {50, 70}}, 1, true},
		"a gap, few foreign frames": {[]int{0, 1, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {5, 15}, {55, 60}}, 1, true},
		"a gap, too many of them":   {[]int{0, 1, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {5, 16}, {55, 60}}, 1, false},
		"a gap, higher ones in it":  {[]int{0, 1, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {80, 90}, {55, 60}}, 1, true},
		"a gap, another marker":     {[]int{0, 1, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {5, 15}, {55, 60}}, 2, false},
		"a gap after a repeat":      {[]int{0, 1, 0, 0}, [][2]int64{{0, 50}, {0, 5}, {10, 40}, {55, 60}}, 1, true},
		"no gap, foreign frames":    {[]int{0, 1, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {5, 15}, {50, 60}}, 1, true},
		"below its second stretch":  {[]int{0, 0, 1, 0}, [][2]int64{{0, 50}, {50, 70}, {0, 5}, {60, 65}}, 1, false},
		"a gap right after it":      {[]int{0, 1, 0}, [][2]int64{{0, 50}, {0, 5}, {55, 60}}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf(test.origins, test.ranges...)
			found.origins[1].foreign, found.stretches[test.marked].marked = true, true

			assert.Equal(t, test.want, found.continues(1, []bool{true, false}))
		})
	}

	found := surveyOf([]int{0, 1, 2, 1, 1}, [2]int64{0, 45}, [2]int64{47, 60}, [2]int64{0, 5}, [2]int64{30, 60}, [2]int64{65, 90})
	assert.True(t, found.continues(1, []bool{true, true, false}), "the stream had jumped to another origin")
	assert.False(t, found.continues(0, []bool{true, true, false}), "it jumps there only later")
}

// TestSurveyOwns checks what speaks against an origin that the numbers jump to. A repeat that goes over the jump does
// not.
func TestSurveyOwns(t *testing.T) {
	t.Parallel()

	// ranges are the first number of each stretch and the one after its last.
	for name, test := range map[string]struct {
		ranges  [][2]int64
		origins []int
		want    bool
	}{
		"nothing":                     {[][2]int64{{0, 50}, {90, 100}}, []int{0, 1}, true},
		"a repeat below the jump":     {[][2]int64{{0, 50}, {90, 100}, {10, 40}}, []int{0, 1, 0}, true},
		"the stream goes on":          {[][2]int64{{0, 50}, {90, 100}, {40, 60}}, []int{0, 1, 0}, false},
		"it ends where it jumped":     {[][2]int64{{0, 50}, {90, 100}, {40, 50}}, []int{0, 1, 0}, false},
		"it jumps again":              {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {90, 120}}, []int{0, 1, 0, 1}, true},
		"it goes on, then jumps":      {[][2]int64{{0, 50}, {90, 100}, {40, 60}, {90, 120}}, []int{0, 1, 0, 1}, false},
		"it jumps to other ones":      {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {70, 80}}, []int{0, 1, 0, 2}, false},
		"it jumps to higher ones":     {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {120, 130}}, []int{0, 1, 0, 2}, false},
		"it goes on after both jumps": {[][2]int64{{0, 50}, {90, 100}, {40, 50}, {90, 100}, {45, 55}}, []int{0, 1, 0, 1, 0}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf(test.origins, test.ranges...)

			assert.Equal(t, test.want, found.owns(1))
		})
	}

	// The second of two jumps is in the repeat too.
	twice := []int{0, 1, 2, 0, 1, 2}
	found := surveyOf(twice, [2]int64{0, 50}, [2]int64{60, 70}, [2]int64{90, 100}, [2]int64{40, 50}, [2]int64{60, 70}, [2]int64{90, 95})

	assert.True(t, found.owns(2))
}
