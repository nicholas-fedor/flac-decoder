// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSurveyCovered checks which of the earlier stretches need no comparison of their own with the last one. Only those
// of the same origin cover each other.
func TestSurveyCovered(t *testing.T) {
	t.Parallel()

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
		found := surveyOf(test.origins, test.ranges...)

		for before, want := range test.want {
			assert.Equal(t, want, found.covered(2, before), "%s, stretch %d", name, before)
		}
	}
}

// TestSurveyStartsAgain checks when the number 0 has come again. The first stretch does not count, nor does one whose
// origin is not known.
func TestSurveyStartsAgain(t *testing.T) {
	t.Parallel()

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
		assert.Equal(t, test.want, surveyOf(test.origins, test.ranges...).startsAgain(), name)
	}
}

// TestSurveyUnite checks that origins with the same frames as a stretch become one, with the highest stretch of all. One
// that is foreign to the stream itself becomes one with it only by frames that no two streams share.
func TestSurveyUnite(t *testing.T) {
	t.Parallel()

	const none, silent, start, same, other = likenessNone, likenessSilent, likenessStart, likenessSame, likenessOther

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
		found := surveyOf([]int{0, 1, 2}, [2]int64{0, 50}, [2]int64{60, 80}, [2]int64{85, 90})
		found.origins[1].foreign = test.foreign

		index, together := found.unite(test.shown)
		assert.Equal(t, test.want, index, name)
		assert.Equal(t, test.together, together, name)

		for at, want := range test.origins {
			assert.Equal(t, want, found.stretches[at].origin, name)
			assert.GreaterOrEqual(t, found.stretches[found.origins[want].top].next, found.stretches[at].next, name)
		}
	}
}

// TestStretchMeets checks when the frames of two stretches need a look.
func TestStretchMeets(t *testing.T) {
	t.Parallel()

	row := rowOf(0, 80, numbered(5, 80, false), numbered(6, 80, false))

	for name, test := range map[string]struct {
		other stretch
		want  bool
	}{
		"the frame before": {rowOf(0, 80, numbered(4, 80, false)), false},
		"the first":        {rowOf(0, 80, numbered(5, 80, false)), true},
		"the last":         {rowOf(0, 80, numbered(6, 80, false)), true},
		"the frame after":  {rowOf(0, 80, numbered(7, 80, false)), false},
	} {
		assert.Equal(t, test.want, row.meets(&test.other), name)
		assert.Equal(t, test.want, test.other.meets(&row), name)
	}
}
