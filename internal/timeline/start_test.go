// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// TestBegin checks which frames before the first whole one count as lost. A long gap shows that the stream was joined
// midway, unless silence stands for it.
func TestBegin(t *testing.T) {
	t.Parallel()

	// Each case has the first sample by STREAMINFO and by the seek table, that of the audio and the one from which frames
	// are lost.
	for name, test := range map[string]struct {
		start, splice, index, want int64
	}{
		"nothing before it":          {0, 0, 0, 0},
		"a short gap":                {0, 0, 50 * 80, 0},
		"a longer one":               {0, 0, 51 * 80, 51 * 80},
		"a splice":                   {0, 400 * 80, 400 * 80, 0},
		"a short gap after a splice": {0, 400 * 80, 450 * 80, 0},
		"a longer one after it":      {0, 400 * 80, 451 * 80, 451 * 80},
		"below the splice":           {0, 400 * 80, 80, 0},
		"no metadata":                {Unknown, 0, 80, 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Start: Place{Sample: test.start}, Splice: test.splice, Last: numbered(60, 80, false)}

			stands.Begin(test.index)
			assert.Equal(t, test.index, stands.Start.Sample)
			assert.Equal(t, test.want, stands.Lost)
		})
	}
}

// TestStarting checks that the start is over with the first whole frame, and that a move goes back to it.
func TestStarting(t *testing.T) {
	t.Parallel()

	stands := Position{Start: Place{Sample: 160}, Step: 80}

	stands.MoveTo(160)
	assert.True(t, stands.Starting())

	stands.Pass(numbered(2, 80, false), 0, 100)
	assert.False(t, stands.Starting())

	stands.MoveTo(400)
	assert.False(t, stands.Starting())

	stands.MoveTo(160)
	assert.True(t, stands.Starting())
}

// TestPassStart checks when the gap before the first whole frame gives silence. The bytes and the headers of the damaged
// frames have to account for all of it. In a stream that is joined midway, they do not.
func TestPassStart(t *testing.T) {
	t.Parallel()

	// Each case has the first sample by the seek table, the number of the first whole frame and the bytes before it. The
	// damaged frames with whole headers are in a row, and some bytes come before them. A whole frame takes 100 bytes and
	// the largest one 150.
	for name, test := range map[string]struct {
		splice, number, lost int64
		headers              []int64
		before               int64
		want                 int64
	}{
		"the first frame":                   {0, 0, 0, nil, 0, 0},
		"joined at the second frame":        {0, 1, 0, nil, 0, 0},
		"joined far on":                     {0, 5000, 0, nil, 0, 0},
		"joined in a frame":                 {0, 5000, 99, nil, 0, 0},
		"joined in the first frame":         {0, 1, 40, nil, 0, 80},
		"joined in the second frame":        {0, 2, 99, nil, 0, 0},
		"joined in the largest frame":       {0, 2, 150, nil, 0, 0},
		"joined before damaged frames":      {0, 120, 4000, sequence(80, 120), 0, 0},
		"joined in a frame before them":     {0, 120, 4100, sequence(80, 120), 100, 0},
		"one damaged":                       {0, 1, 100, nil, 0, 80},
		"many damaged":                      {0, 200, 20000, nil, 0, 200 * 80},
		"half of their bytes":               {0, 200, 9950 + 150, nil, 0, 200 * 80},
		"fewer bytes":                       {0, 200, 9949 + 150, nil, 0, 0},
		"quiet ones with headers":           {0, 200, 1600, sequence(0, 200), 0, 200 * 80},
		"most of them":                      {0, 200, 1600, sequence(0, 150), 0, 0},
		"later headers":                     {0, 200, 20000, sequence(100, 200), 10000, 200 * 80},
		"headers out of order":              {0, 10, 1000, []int64{8, 0, 1, 2, 3, 4, 5, 6, 7, 9}, 0, 10 * 80},
		"in the metadata":                   {0, 10, -5000, sequence(0, 10), -9000, 0},
		"a header in the metadata":          {0, 10, 1000, []int64{5}, -200, 10 * 80},
		"a header with a wrong number":      {0, 3, 300, []int64{5000}, 100, 3 * 80},
		"a wrong number among quiet ones":   {0, 200, 1600, slices.Insert(sequence(0, 200), 100, 5000), 0, 200 * 80},
		"a repeat among them":               {0, 200, 1600, slices.Insert(sequence(0, 200), 100, 3), 0, 200 * 80},
		"one header again and again":        {0, 200, 1600, make([]int64, 200), 0, 0},
		"repeats before the last frame":     {0, 200, 1600, append(make([]int64, 199), 199), 0, 0},
		"a wrong number at the end":         {0, 200, 1600, append(sequence(0, 199), 5000), 0, 200 * 80},
		"two of them in turn":               {0, 200, 1600, slices.Repeat([]int64{0, 1}, 100), 0, 0},
		"headers after the whole frame":     {0, 200, 1600, append(sequence(0, 1), sequence(5000, 5200)...), 0, 0},
		"damaged after a splice":            {400 * 80, 402, 200 + 150, nil, 0, 2 * 80},
		"nothing after a splice":            {400 * 80, 400, 0, nil, 0, 0},
		"a splice above the first frame":    {400 * 80, 3, 300, nil, 0, 3 * 80},
		"a splice above the damaged frames": {2 * 80, 3, 300, sequence(0, 3), 0, 3 * 80},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Splice: test.splice, LargestFrame: 150, Step: 80}

			for at, number := range test.headers {
				stands.Miss(numbered(number, 80, false), test.before+int64(at)*100)
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.number, 80, false), test.lost, 100))
			assert.False(t, stands.Broken)
			assert.Equal(t, (test.number+1)*80, stands.Next)
		})
	}
}

// TestPassStartUnknown checks that the largest frame is an uncompressed one when STREAMINFO does not give its size. A
// first whole frame that is far smaller does not make the bytes account for more frames.
func TestPassStartUnknown(t *testing.T) {
	t.Parallel()

	header := frame.Header{Number: 3, BlockSize: 80, Channels: 2, BitDepth: 16}

	// The rest of a frame takes up to 320 bytes, and shows one frame. The other two take at least 40 bytes each, since a
	// frame takes a quarter of the largest one and half of the bytes are enough.
	for lost, want := range map[int64]int64{320: 0, 399: 0, 400: 3 * 80} {
		stands := Position{Step: 80}

		assert.Equal(t, want, stands.Pass(header, lost, 14), "%d bytes", lost)
	}
}

// TestPassStartBlocks checks that the size of the first whole block does not decide in a stream whose blocks differ. One
// frame can hold as many samples as the longest block.
func TestPassStartBlocks(t *testing.T) {
	t.Parallel()

	const (
		longest = 4096
		largest = 12000
	)

	for name, test := range map[string]struct{ blocks, lost, want int64 }{
		"one damaged":       {1, largest * 3 / 4, longest},
		"many damaged":      {60, 60 * largest * 3 / 4, 60 * longest},
		"joined in a frame": {2, largest, 0},
	} {
		for _, size := range []int{256, 1024, longest} {
			stands, header := Position{Largest: longest, LargestFrame: largest, Step: 1}, numbered(test.blocks*longest, size, true)

			assert.Equal(t, test.want, stands.Pass(header, test.lost, int64(size)*2), "%s before %d samples", name, size)
		}
	}
}

// TestPassStartOverlap checks that samples in more than one damaged frame count once. Numbers that count samples can be
// closer than the blocks are long, whether or not the headers mark them. The last damaged frame can be far from the
// others.
func TestPassStartOverlap(t *testing.T) {
	t.Parallel()

	for _, variable := range []bool{false, true} {
		for apart, want := range map[int64]int64{1: 0, 40: 0, 80: 200 * 80} {
			stands := Position{LargestFrame: 150, Step: 1}

			for at := range int64(200) {
				number := at * apart
				if at == 199 {
					number = 199 * 80
				}

				stands.Miss(numbered(number, 80, variable), at*8)
			}

			assert.Equal(t, want, stands.Pass(numbered(200*80, 80, variable), 1600, 100), "%t, %d apart", variable, apart)
		}
	}
}

// TestPassStartLast checks that the last damaged frame counts for its whole block, also when that is far longer than the
// first whole one.
func TestPassStartLast(t *testing.T) {
	t.Parallel()

	stands := Position{LargestFrame: 150, Step: 1}

	stands.Miss(numbered(0, 4096, true), 0)
	assert.Equal(t, int64(4096), stands.Pass(numbered(4096, 80, true), 10, 100))
}

// sequence returns the numbers from one up to another one, which it leaves out.
func sequence(from, to int64) []int64 {
	numbers := make([]int64, 0, to-from)
	for number := from; number < to; number++ {
		numbers = append(numbers, number)
	}

	return numbers
}
