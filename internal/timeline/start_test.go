// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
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

			// The first whole block can be the short last one.
			for _, size := range []int{80, 16} {
				stands := Position{
					Start: Place{Sample: test.start}, Splice: test.splice, Last: numbered(60, size, false), Step: 80,
				}

				stands.Begin(test.index)
				assert.Equal(t, test.index, stands.Start.Sample)
				assert.Equal(t, test.want, stands.Lost, "%d samples", size)
			}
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
// frames have to account for all of it, but for 50 blocks after the first of those. In a stream that is joined midway,
// they do not.
func TestPassStart(t *testing.T) {
	t.Parallel()

	// Each case has the first sample by the seek table, the number of the first whole frame and the bytes before it. The
	// damaged frames with whole headers are in a row, and some bytes come before them. A whole frame takes 100 bytes, the
	// largest one 150 by STREAMINFO and an uncompressed one 320.
	for name, test := range map[string]struct {
		splice, number, lost int64
		headers              []int64
		before               int64
		want                 int64
	}{
		"the first frame":               {0, 0, 0, nil, 0, 0},
		"joined at the second frame":    {0, 1, 0, nil, 0, 0},
		"joined far on":                 {0, 5000, 0, nil, 0, 0},
		"joined in a frame":             {0, 5000, 99, nil, 0, 0},
		"joined in the first frame":     {0, 1, 40, nil, 0, 80},
		"joined in the second frame":    {0, 2, 99, nil, 0, 0},
		"joined in the largest frame":   {0, 2, 150, nil, 0, 0},
		"joined before damaged frames":  {0, 120, 4000, sequence(80, 120), 0, 0},
		"joined in a frame before them": {0, 120, 4100, sequence(80, 120), 100, 0},
		"one damaged":                   {0, 1, 100, nil, 0, 80},
		"many damaged":                  {0, 200, 20000, nil, 0, 200 * 80},
		"half of their bytes":           {0, 200, 9950 + 320, nil, 0, 200 * 80},
		"fewer bytes":                   {0, 200, 9949 + 320, nil, 0, 0},
		"quiet ones with headers":       {0, 200, 1600, sequence(0, 200), 0, 200 * 80},
		"all but 50 of them":            {0, 200, 1600, sequence(0, 150), 0, 200 * 80},
		"all but 51 of them":            {0, 200, 1600, sequence(0, 149), 0, 0},
		"the same with a low one that does not count": {
			0, 200, 1700, slices.Insert(sequence(1, 149), 70, 0), 100, 0,
		},
		"just enough bytes with headers":    {0, 194, 10000, sequence(0, 100), 0, 194 * 80},
		"too few bytes with headers":        {0, 195, 10000, sequence(0, 100), 0, 0},
		"a low number that does not count":  {0, 200, 20000, slices.Insert(sequence(60, 200), 130, 3), 6000, 200 * 80},
		"the same in a joined stream":       {0, 120, 8000, slices.Insert(sequence(40, 120), 78, 3), 0, 0},
		"bytes before the first header":     {0, 400, 20000, []int64{100}, 19900, 0},
		"later headers":                     {0, 200, 20000, sequence(100, 200), 10000, 200 * 80},
		"headers out of order":              {0, 10, 1000, []int64{8, 0, 1, 2, 3, 4, 5, 6, 7, 9}, 0, 10 * 80},
		"in the metadata":                   {0, 10, -5000, sequence(0, 10), -9000, 0},
		"a header in the metadata":          {0, 10, 1000, []int64{5}, -200, 10 * 80},
		"a header with a wrong number":      {0, 3, 300, []int64{5000}, 100, 3 * 80},
		"two headers with wrong numbers":    {0, 3, 300, []int64{5000, 5001}, 100, 3 * 80},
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

// TestPassStartUnderstated checks that sizes in STREAMINFO that are too low do not make the rest of one frame account
// for a long gap in a stream that is joined midway. The first whole frame is a silent one.
func TestPassStartUnderstated(t *testing.T) {
	t.Parallel()

	// Each case has the maximum block size and the maximum frame size in STREAMINFO, and what the numbers count. Then come
	// the size of the first whole block and how many blocks of that size are missing before it.
	for name, test := range map[string]struct {
		largest      int
		largestFrame int64
		step         Numbering
		size         int
		blocks, want int64
	}{
		"the right sizes":                    {4096, 12000, 4096, 4096, 1500, 0},
		"a low frame size":                   {4096, 10, 4096, 4096, 1500, 0},
		"the same over 51 blocks":            {4096, 10, 4096, 4096, 51, 0},
		"the same over 50 blocks":            {4096, 10, 4096, 4096, 50, 50 * 4096},
		"a low block size":                   {16, 0, 1, 4096, 3, 0},
		"a low block size and a short block": {16, 12000, 1, 256, 60, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: test.largest, LargestFrame: test.largestFrame, Step: test.step}
			header := numbered(test.blocks*int64(test.size)/int64(test.step), test.size, test.step == 1)

			assert.Equal(t, test.want, stands.Pass(header, 11000, 14))
		})
	}
}

// TestPassStartSplit checks that a damaged header does not split a long gap into two short ones, each of which a maximum
// frame size that is too low can account for. Frames that headers or bytes show do not make the gap longer.
func TestPassStartSplit(t *testing.T) {
	t.Parallel()

	const size = 4096

	// Each case has the maximum frame size in STREAMINFO and the bytes before and after the start of the first damaged
	// frame with a whole header. Then come the numbers of all such frames and that of the first whole frame.
	for name, test := range map[string]struct {
		largestFrame, before, after int64
		headers                     []int64
		number, want                int64
	}{
		"50 blocks before the header":   {10, 11000, 9000, []int64{50}, 51, 51 * size},
		"25 blocks before and 25 after": {10, 11000, 9000, []int64{25}, 51, 51 * size},
		"25 blocks before and 26 after": {10, 11000, 9000, []int64{25}, 52, 0},
		"50 blocks before and 50 after": {10, 11000, 9000, []int64{50}, 101, 0},
		"many headers after two frames": {12000, 18000, 60 * 9000, sequence(2, 62), 62, 62 * size},
		"many bytes after two frames":   {12000, 18000, 50 * 9000, []int64{2}, 52, 52 * size},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: size, LargestFrame: test.largestFrame, Step: size}

			for at, number := range test.headers {
				stands.Miss(numbered(number, size, false), test.before+int64(at)*9000)
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.number, size, false), test.before+test.after, 14))
		})
	}
}

// TestPassStartBlocks checks that the size of the first whole block does not decide in a stream whose blocks differ. One
// frame can hold as many samples as the longest block. That also holds after a damaged header.
func TestPassStartBlocks(t *testing.T) {
	t.Parallel()

	const (
		longest = 4096
		largest = 12000
	)

	// blocks is the number of longest blocks before the header, and lost is the number of bytes in their place. want is
	// the number of silent samples.
	for name, test := range map[string]struct{ blocks, lost, want int64 }{
		"one damaged":       {1, largest * 3 / 4, longest},
		"two damaged":       {2, 2 * largest * 3 / 4, 2 * longest},
		"many damaged":      {60, 60 * largest * 3 / 4, 60 * longest},
		"joined in a frame": {2, largest, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, size := range []int{128, 1024, longest} {
				stands, header := Position{Largest: longest, LargestFrame: largest, Step: 1}, numbered(test.blocks*longest, size, true)

				assert.Equal(t, test.want, stands.Pass(header, test.lost, int64(size)*2), "before %d samples", size)
			}
		})
	}

	// The two blocks after a damaged header take more than 50 blocks as short as the whole one.
	stands := Position{Largest: longest, LargestFrame: largest, Step: 1}

	stands.Miss(numbered(0, longest, true), 0)
	assert.EqualValues(t, 3*longest, stands.Pass(numbered(3*longest, 128, true), 3*7500, 256))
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

// TestPassStartQuiet checks that a damaged header with a wrong number does not make a silent frame give minutes of silence
// in a stream that is joined midway.
func TestPassStartQuiet(t *testing.T) {
	t.Parallel()

	stands := Position{Largest: 4096, LargestFrame: 12000, Step: 4096}

	stands.Miss(numbered(0, 4096, false), 0)
	assert.Zero(t, stands.Pass(numbered(5000, 4096, false), 40000, 14))
}

// TestPassStartLimit checks that up to 50 blocks can be missing without a trace after a damaged header where the numbers
// count frames. Neither a wrong maximum block size in STREAMINFO nor a short last block changes that.
func TestPassStartLimit(t *testing.T) {
	t.Parallel()

	// Each case has the maximum block size, the size of the first whole block and its number.
	for name, test := range map[string]struct {
		largest, size int
		number, want  int64
	}{
		"50 blocks and a wrong maximum":    {65535, 80, 51, 51 * 80},
		"51 blocks and a wrong maximum":    {65535, 80, 52, 0},
		"50 blocks before the short block": {80, 16, 51, 51 * 80},
		"51 blocks before the short block": {80, 16, 52, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: test.largest, LargestFrame: 150, Step: 80}

			stands.Miss(numbered(0, 80, false), 0)
			assert.Equal(t, test.want, stands.Pass(numbered(test.number, test.size, false), 20, 14))
		})
	}
}

// TestPassStartLong checks how many samples long damaged blocks count for before a short whole one. Up to 4,000 samples
// can be missing there without a trace, or one block of the maximum size.
func TestPassStartLong(t *testing.T) {
	t.Parallel()

	// Each case has the maximum block size, the numbers and the block sizes of the damaged frames, and the number of the
	// whole one.
	for name, test := range map[string]struct {
		largest     int
		damaged     [][2]int
		whole, want int64
	}{
		"a header inside a long block":    {0, [][2]int{{0, 65535}, {100, 80}}, 65535, 65535},
		"a block that leads into the end": {0, [][2]int{{0, 80}, {4100, 4096}}, 4200, 0},
		"one long block without a header": {4096, [][2]int{{0, 4096}, {2 * 4096, 4096}}, 3 * 4096, 3 * 4096},
		"two of them":                     {4096, [][2]int{{0, 4096}, {3 * 4096, 4096}}, 4 * 4096, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: test.largest, LargestFrame: 150, Step: 1}

			for at, damaged := range test.damaged {
				stands.Miss(numbered(int64(damaged[0]), damaged[1], true), int64(at)*10)
			}

			assert.Equal(t, test.want, stands.Pass(numbered(test.whole, 80, true), 20, 100))
		})
	}
}

// TestPassStartLargest checks that a maximum block size below that of the first whole block does not make damaged headers
// count for less. A right one limits a block whose size is wrong.
func TestPassStartLargest(t *testing.T) {
	t.Parallel()

	const size = 4096

	// Each case has the maximum block size, the size in the header of the damaged frame and the silence.
	for name, test := range map[string]struct {
		largest, damaged int
		want             int64
	}{
		"the right sizes":     {size, size, 200 * size},
		"a maximum too low":   {16, size, 200 * size},
		"an unknown maximum":  {0, size, 200 * size},
		"a header with 65535": {size, 65535, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Largest: test.largest, LargestFrame: 12000, Step: 1}

			// Only the first header is there when its size is wrong.
			for at := range int64(200) {
				if at == 0 || test.damaged == size {
					stands.Miss(numbered(at*size, test.damaged, true), at*8)
				}
			}

			assert.Equal(t, test.want, stands.Pass(numbered(200*size, size, true), 1600, 12000))
		})
	}
}

// sequence returns the numbers from one up to another one, which it leaves out.
func sequence(from, to int64) []int64 {
	numbers := make([]int64, 0, to-from)
	for number := from; number < to; number++ {
		numbers = append(numbers, number)
	}

	return numbers
}
