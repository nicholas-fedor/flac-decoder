// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestLenManyStarts checks the length of files with more starts than pairs of stretches can be compared. Each pair of
// streams with the same silent start differs. All parts of a stream that starts again are the same.
func TestLenManyStarts(t *testing.T) {
	t.Parallel()

	const size, starts = 80, 20

	made := flactest.FixedRecording(214, 2, 200, size).Frames

	others, again := make([][]byte, 0, starts*(50+starts)), make([][]byte, 0, starts*(20+starts))

	for at := range starts {
		others = append(others, quietStream(uint64(215+at), maxCompared, 50+at, size).Frames...)
		again = append(again, made[:20+at]...)
	}

	again = append(again, made...)
	again = append(again, made[:15]...)

	// This stream starts again and has jumped by then. The other one starts with the same silence.
	first, second := quietStream(210, 12, 200, size).Frames, quietStream(211, 12, 200, size).Frames
	jumped := slices.Concat(first[:100], first[:5], first[150:], second[:30], first[50:], slices.Repeat(first[20:21], 140))

	// want is the length in frames, whatever the length in STREAMINFO is.
	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"other streams":     {others, 50},
		"one starts again":  {again, 200},
		"both, that before": {slices.Concat(again, others), 200},
		"both, and a jump":  {jumped, 200},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, total := range []uint64{0, uint64(test.want), 10, 800} {
				file := append(flactest.FixedInfo(size, total*size), slices.Concat(test.audio...)...)

				checkLength(t, file, test.want*size, "with a length of %d", total)
			}
		})
	}
}

// TestLenSharedSilence checks that a silent repeat proves nothing where two streams are silent in the same place. The
// numbers of the repeat do not start at 0.
func TestLenSharedSilence(t *testing.T) {
	t.Parallel()

	const size = 80

	first := slices.Concat(flactest.FixedRecording(212, 2, 100, size).Frames, quietStream(212, 110, 400, size).Frames[100:])
	other := slices.Concat(flactest.FixedRecording(213, 2, 100, size).Frames, quietStream(213, 110, 500, size).Frames[100:])

	for _, repeat := range [][][]byte{first[100:105], first[120:125]} {
		for _, total := range []uint64{0, 10, 800} {
			file := slices.Concat(flactest.FixedInfo(size, total*size), slices.Concat(first...), slices.Concat(other[90:]...), slices.Concat(repeat...))

			checkLength(t, file, 400*size, "with a length of %d", total)
		}
	}
}

// TestSurveyCovered checks which of the earlier stretches need no comparison of their own with the last one. Only those
// of the same origin cover each other.
func TestSurveyCovered(t *testing.T) {
	t.Parallel()

	// want tells for each stretch but the last whether another one covers it.
	for name, test := range map[string]struct {
		origins []int
		ranges  [][2]int64
		want    []bool
	}{
		"one goes further":       {[]int{0, 0, 0}, [][2]int64{{0, 20}, {0, 50}, {0, 90}}, []bool{true, false}},
		"both go past the last":  {[]int{0, 0, 0}, [][2]int64{{0, 50}, {0, 90}, {0, 20}}, []bool{false, true}},
		"one starts earlier":     {[]int{0, 0, 0}, [][2]int64{{30, 50}, {0, 50}, {0, 90}}, []bool{true, false}},
		"each has some for them": {[]int{0, 0, 0}, [][2]int64{{0, 50}, {30, 70}, {0, 90}}, []bool{false, false}},
		"another origin":         {[]int{0, 1, 0}, [][2]int64{{0, 20}, {0, 50}, {0, 90}}, []bool{false, false}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf(test.origins, test.ranges...)

			for before, want := range test.want {
				assert.Equal(t, want, found.covered(2, before), "stretch %d", before)
			}
		})
	}
}

// TestSurveyStartsAgain checks when the number 0 has come again. The first stretch does not count, nor does one whose
// origin is not known.
func TestSurveyStartsAgain(t *testing.T) {
	t.Parallel()

	// ranges are the first number of each stretch and the one after its last.
	for name, test := range map[string]struct {
		origins []int
		ranges  [][2]int64
		want    bool
	}{
		"the stream again": {[]int{0, 1, 0}, [][2]int64{{0, 50}, {60, 70}, {0, 20}}, true},
		"another one":      {[]int{0, 1}, [][2]int64{{5, 50}, {0, 20}}, true},
		"a repeat":         {[]int{0, 0}, [][2]int64{{0, 50}, {10, 20}}, false},
		"not known yet":    {[]int{0}, [][2]int64{{0, 50}, {0, 20}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, surveyOf(test.origins, test.ranges...).startsAgain())
		})
	}
}

// TestSurveyUnite checks that origins with the same frames as a stretch become one, with the highest stretch of all. One
// that is foreign to the stream itself becomes one with it only by frames that no two streams share.
func TestSurveyUnite(t *testing.T) {
	t.Parallel()

	const none, silent, start, same, other = likenessNone, likenessSilent, likenessStart, likenessSame, likenessOther

	// shown is what the comparison of the new stretch with each of the three shows.
	for name, test := range map[string]struct {
		shown []likeness
		// origins are those of the three stretches afterward.
		origins  []int
		foreign  bool
		want     int
		together likeness
	}{
		"none":                 {[]likeness{other, none, other}, []int{0, 1, 2}, false, 3, none},
		"one":                  {[]likeness{other, silent, none}, []int{0, 1, 2}, false, 1, silent},
		"two":                  {[]likeness{other, same, silent}, []int{0, 1, 1}, false, 1, same},
		"all":                  {[]likeness{silent, start, start}, []int{0, 0, 0}, false, 0, start},
		"a foreign start":      {[]likeness{start, start, none}, []int{0, 1, 2}, true, 0, start},
		"a foreign silence":    {[]likeness{same, silent, none}, []int{0, 1, 2}, true, 0, same},
		"foreign beside it":    {[]likeness{silent, same, none}, []int{0, 1, 2}, true, 0, silent},
		"foreign, by a repeat": {[]likeness{same, same, none}, []int{0, 0, 2}, true, 0, same},
		"only a foreign one":   {[]likeness{other, start, start}, []int{0, 1, 1}, true, 1, start},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := surveyOf([]int{0, 1, 2}, [2]int64{0, 50}, [2]int64{60, 80}, [2]int64{85, 90})
			found.origins[1].foreign = test.foreign

			index, together := found.unite(test.shown)
			assert.Equal(t, test.want, index)
			assert.Equal(t, test.together, together)

			for at, want := range test.origins {
				assert.Equal(t, want, found.stretches[at].origin)
				assert.GreaterOrEqual(t, found.stretches[found.origins[want].top].next, found.stretches[at].next)
			}
		})
	}
}

// TestStretchMeets checks when the frames of two stretches need a look.
func TestStretchMeets(t *testing.T) {
	t.Parallel()

	row := rowOf(0, 80, numbered(5, 80, false), numbered(6, 80, false))

	// The answer is the same whichever of the two stretches gives it.
	for name, test := range map[string]struct {
		other stretch
		want  bool
	}{
		"the frame before": {rowOf(0, 80, numbered(4, 80, false)), false},
		"the first":        {rowOf(0, 80, numbered(5, 80, false)), true},
		"the last":         {rowOf(0, 80, numbered(6, 80, false)), true},
		"the frame after":  {rowOf(0, 80, numbered(7, 80, false)), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, row.meets(&test.other))
			assert.Equal(t, test.want, test.other.meets(&row))
		})
	}
}
