// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// frameBytes is the size of each frame in the stretches that rowOf makes.
const frameBytes = 100

// rowOf returns a stretch of frames that take up 100 bytes each.
//
// Parameters:
//   - offset: where the first one starts.
//   - step: what one step of their numbers stands for.
//   - headers: their headers.
//
// Returns:
//   - stretch: the stretch.
func rowOf(offset int64, step int, headers ...frame.Header) stretch {
	row := stretch{step: step}
	row.first = mark{offset: offset, sample: headers[0].FirstSample(step), stream: offset, header: headers[0]}

	for at, header := range headers {
		from := offset + int64(at)*frameBytes

		row.add(mark{offset: from, stream: from, header: header})
	}

	row.end.offset += frameBytes
	row.end.stream = row.end.offset
	row.until = row.end.offset

	return row
}

// thin returns so many frames of a stream, with two missing after each.
//
// Parameters:
//   - frames: the frames of the stream.
//   - count: how many.
//
// Returns:
//   - [][]byte: the frames that are left.
func thin(frames [][]byte, count int) [][]byte {
	kept := make([][]byte, 0, count)
	for at := range count {
		kept = append(kept, frames[3*at])
	}

	return kept
}

// TestStretchCount checks what the header right after the first frame of a stretch shows about their numbers.
func TestStretchCount(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		first, next frame.Header
		step        int
		want        int
	}{
		"frames, as before":            {numbered(5, 80, false), numbered(6, 80, false), 80, 80},
		"frames in the first blocks":   {numbered(5, 80, false), numbered(6, 80, false), 160, 160},
		"frames after sample numbers":  {numbered(5, 80, false), numbered(6, 80, false), 1, 80},
		"samples after frame numbers":  {numbered(400, 80, false), numbered(480, 80, false), 80, 1},
		"nothing where one is missing": {numbered(5, 80, false), numbered(7, 80, false), 1, 1},
		"nothing with marked ones":     {numbered(400, 80, true), numbered(480, 80, true), 80, 80},
	} {
		row := rowOf(0, test.step, test.first)
		row.count(test.next)

		assert.Equal(t, test.want, row.step, name)
		assert.Equal(t, test.first.FirstSample(test.want), row.first.sample, name)
		assert.Equal(t, row.first.sample, row.last.sample, name)
	}

	// The number of the next frame is a block above that of the first one here.
	row := rowOf(0, 80, numbered(5, 80, false), numbered(84, 80, false))
	row.count(numbered(85, 80, false))

	assert.Equal(t, 80, row.step)
	assert.Equal(t, int64(84), row.last.header.Number)
}

// TestStretchGoesOn checks which header is the next one of a stretch.
func TestStretchGoesOn(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		row  stretch
		next frame.Header
		want bool
	}{
		"the next frame":            {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 80, false), true},
		"a missing frame":           {rowOf(0, 80, numbered(5, 80, false)), numbered(7, 80, false), false},
		"a shorter last frame":      {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 40, false), true},
		"a longer frame":            {rowOf(0, 80, numbered(5, 80, false)), numbered(6, 81, false), false},
		"one after a shorter frame": {rowOf(0, 80, numbered(5, 80, false), numbered(6, 40, false)), numbered(7, 40, false), false},
		"the next sample":           {rowOf(0, 1, numbered(400, 80, false)), numbered(480, 200, false), true},
		"a missing sample":          {rowOf(0, 1, numbered(400, 80, false)), numbered(481, 80, false), false},
		"the next marked one":       {rowOf(0, 80, numbered(400, 80, true)), numbered(480, 200, true), true},
		"unmarked after marked":     {rowOf(0, 1, numbered(400, 80, true)), numbered(480, 80, false), false},
		"marked after unmarked":     {rowOf(0, 80, numbered(400, 80, false)), numbered(480, 80, true), false},
	} {
		assert.Equal(t, test.want, test.row.goesOn(test.next), name)
	}
}

// TestStretchLeads checks when a stretch can go on where another one ends. The bytes that are lost between the two have
// to be at least half of what the missing frames would take, apart from one that can be gone without a trace.
func TestStretchLeads(t *testing.T) {
	t.Parallel()

	// Ten frames with the numbers 0 to 9.
	frames := make([]frame.Header, 0, 10)
	for number := range int64(10) {
		frames = append(frames, numbered(number, 80, false))
	}

	whole := rowOf(0, 80, frames...)
	ended := rowOf(0, 80, append(slices.Clone(frames[:9]), numbered(9, 40, false))...)

	// These two frames take up 50 bytes each.
	small := rowOf(1100, 80, numbered(14, 80, false), numbered(15, 80, false))
	small.last.stream -= 50
	small.end.stream -= 100

	single := rowOf(1100, 80, numbered(14, 80, false))
	single.end.stream -= 50

	for name, test := range map[string]struct {
		before stretch
		next   stretch
		lost   int64
		want   bool
	}{
		"the next frame":                  {whole, rowOf(1000, 80, numbered(10, 80, false)), 0, true},
		"a lower number":                  {whole, rowOf(1000, 80, numbered(9, 80, false)), 500, false},
		"one gone without a trace":        {whole, rowOf(1000, 80, numbered(11, 80, false)), 0, true},
		"two gone without a trace":        {whole, rowOf(1000, 80, numbered(12, 80, false)), 0, false},
		"half the bytes of three":         {whole, rowOf(1150, 80, numbered(14, 80, false)), 150, true},
		"fewer bytes than that":           {whole, rowOf(1149, 80, numbered(14, 80, false)), 149, false},
		"one frame, then half of another": {rowOf(0, 80, frames[0]), rowOf(150, 80, numbered(3, 80, false)), 50, true},
		"one frame, then less of another": {rowOf(0, 80, frames[0]), rowOf(149, 80, numbered(3, 80, false)), 49, false},
		"numbers that count samples":      {whole, rowOf(1000, 1, numbered(800, 80, false)), 0, false},
		"half the bytes of smaller ones":  {whole, small, 75, true},
		"fewer bytes than those":          {whole, small, 74, false},
		"half of them after smaller ones": {small, rowOf(1300, 80, numbered(20, 80, false), numbered(21, 80, false)), 75, true},
		"before a single small one":       {whole, single, 100, false},
		"marked sample numbers":           {whole, rowOf(1000, 80, numbered(800, 80, true)), 0, false},
		"marked ones on both sides": {
			rowOf(0, 80, numbered(0, 200, true)), rowOf(150, 80, numbered(600, 80, true)), 50, true,
		},
		"a shorter last frame":        {whole, rowOf(1000, 80, numbered(10, 40, false)), 0, true},
		"a longer frame":              {whole, rowOf(1000, 80, numbered(10, 160, false)), 0, false},
		"shorter frames":              {whole, rowOf(1000, 80, numbered(10, 40, false), numbered(11, 40, false)), 0, false},
		"a frame after a shorter one": {ended, rowOf(1000, 80, numbered(10, 80, false)), 0, false},
	} {
		assert.Equal(t, test.want, test.before.leads(&test.next, test.lost), name)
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

// TestStretchShare checks how many bytes some samples of a stretch take up, whatever the sizes of its blocks.
func TestStretchShare(t *testing.T) {
	t.Parallel()

	// The numbers count samples, and each frame has 100 bytes.
	row := rowOf(0, 1, numbered(1000, 118, true), numbered(1118, 130, true), numbered(1248, 152, true))

	for name, test := range map[string]struct{ from, to, want int64 }{
		"all of them":      {0, 2000, 300},
		"the first half":   {1000, 1200, 150},
		"a quarter inside": {1100, 1200, 75},
		"none":             {1400, 1500, 0},
		"none before it":   {0, 1000, 0},
	} {
		assert.Equal(t, test.want, row.share(test.from, test.to), name)
	}
}

// TestStretches checks where stretches start and end, and what their numbers count. The silence for damaged frames counts
// only where the numbers go down.
func TestStretches(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(181, 2, 60, size)
	part := func(from, to int) []byte { return slices.Concat(made.frames[from:to]...) }

	// lost returns a frame of which nothing is left, and the damaged one after it.
	lost := func(at int) []byte { return append(make([]byte, len(made.frames[at])), damaged(made.frames[at+1])...) }

	// Two foreign frames, whose numbers count samples.
	counted := append(noise(182, 2, size, 16).frame(900*size), noise(183, 2, size, 16).frame(901*size)...)

	audio := slices.Concat(part(0, 20), lost(20), part(5, 10), lost(10), part(30, 31), counted, part(30, 31), part(2, 4))

	decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, 0), audio...)))
	require.NoError(t, err)

	decoder.limit = place{offset: unknown, sample: unknown}

	found, err := decoder.stretches(t.Context())
	require.NoError(t, err)

	got := make([][3]int64, 0, 6)
	for _, each := range found.stretches {
		got = append(got, [3]int64{each.first.sample / size, each.end.sample / size, int64(each.step)})
	}

	want := [][3]int64{{0, 22, size}, {5, 10, size}, {30, 31, size}, {900, 902, 1}, {30, 31, size}, {2, 4, size}}
	assert.Equal(t, want, got)
}

// TestInspectCrowded checks what is left of the stretches after the last comparison. Numbers that count something else
// need none.
func TestInspectCrowded(t *testing.T) {
	t.Parallel()

	made := fixedStream(176, 2, 600, 80).frames
	samples := [][]byte{noise(1, 2, 80, 16).frame(9000), noise(2, 2, 80, 16).frame(9080), noise(3, 2, 80, 16).frame(9160)}

	// Each of these frames is a stretch, and the foreign ones after them have the numbers of them all.
	apart := make([][]byte, 0, 130)
	for at := range cap(apart) {
		apart = append(apart, made[4*at])
	}

	across := slices.Concat(apart, fixedStream(178, 2, 600, 80).frames[1:])

	for name, test := range map[string]struct {
		audio     [][]byte
		stretches int
		compared  int
		crowded   bool
	}{
		"few":           {slices.Concat(made[:300], made[5:6], made[200:]), 3, 2, false},
		"other numbers": {slices.Concat(made[:300], samples, made[300:]), 3, 0, false},
		"many":          {slices.Concat(made[:300], slices.Repeat(made[5:6], 130), made[200:]), 121, 120, true},
		"many with one": {across, 130, 120, true},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(80, 0), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		found, err := decoder.inspect(t.Context())
		require.NoError(t, err, name)

		found.cut(decoder.limit)

		last := found.stretches[len(found.stretches)-1]

		assert.Len(t, found.stretches, test.stretches, name)
		assert.Equal(t, test.compared, found.compared, name)
		assert.Equal(t, test.crowded, found.crowded, name)
		assert.Equal(t, decoder.limit.sample, last.next, name)
	}
}

// TestLenStretches checks which frames make up a stretch, by the length of streams that repeat some of their frames.
func TestLenStretches(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(176, 2, frames, size).frames
	repeat, zeros := made[10:20], make([]byte, len(made[0]))

	// holes is the stream with 20 damaged frames.
	holes := slices.Clone(made)
	for at := 100; at < 500; at += 20 {
		holes[at] = zeros
	}

	// Two constant subframes take six bytes, so this frame is far smaller than the others.
	quiet := silence(size)
	small := [][]byte{quiet.header(100).Frame(make([]byte, 6))}

	// These frames have one channel.
	mono := fixedStream(189, 1, 410, size).frames[400:]

	// A copy of the start of the stream comes before another stream, which lacks its first frames.
	late := fixedStream(196, 2, 800, size).frames[700:]
	marked := slices.Concat([][]byte{fixedInfo(size, 0)}, made[400:], [][]byte{fixedInfo(size, 1)}, late)

	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"damaged frames":                 {slices.Concat(holes, repeat), frames},
		"a lost frame after a small one": {slices.Concat(made[:100], small, made[102:300], made[50:100], small), 300},
		"another marker after a copy":    {slices.Concat(made[:300], made[100:400], marked), frames},
		"another format":                 {slices.Concat(made[:300], made[200:400], mono, made[410:]), 400},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, 0), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want*size, length, name)
	}
}

// TestLenCrowded checks how many stretches are told apart, by the length of streams that end with a repeat. There can be
// 256 of them, and 120 comparisons. The last of them then goes up to the end of the file.
func TestLenCrowded(t *testing.T) {
	t.Parallel()

	const frames, size = 900, 80

	made := fixedStream(176, 2, frames, size).frames
	repeat := made[10:20]

	// again returns the start of the stream with a frame of it again so many times. Each needs a comparison.
	again := func(times int) [][]byte { return slices.Concat(made[:300], slices.Repeat(made[5:6], times)) }

	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"the last comparison finds the highest": {slices.Concat(again(119), made[250:], repeat), frames},
		"it comes after the last comparison":    {slices.Concat(again(120), made[250:], repeat), 300},
		"the last goes up to the end":           {slices.Concat(again(140), made[250:]), frames},
		"the last stretch is the highest":       {slices.Concat(thin(made, 255), made[800:], repeat), frames},
		"the highest comes after the last":      {slices.Concat(thin(made, 256), made[800:], repeat), 766},
		"after it, up to the end":               {slices.Concat(thin(made, 256), made[800:]), frames},
		"another stream after the last":         {slices.Concat(thin(made, 280), made[850:], fixedStream(179, 2, 1200, size).frames), frames},
	} {
		// A length that no frame ends at changes nothing.
		for _, total := range []uint64{0, 1500 * size} {
			decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, total), slices.Concat(test.audio...)...)))
			require.NoError(t, err, name)

			length, _ := decoder.Len()
			assert.Equal(t, test.want*size, length, name)
		}
	}
}

// TestSeekCrowded checks seeks in a stream that lacks so many parts that not all stretches are told apart. Each seek
// still finds its frame, or the silence for it, and only the first one reads every header.
func TestSeekCrowded(t *testing.T) {
	t.Parallel()

	const frames, lacking = 1200, 900

	made := fixedStream(164, 2, frames, partBlock)
	audio := fixedInfo(partBlock, 0)

	for at, each := range made.frames {
		if at >= lacking || at%3 == 0 {
			audio = append(audio, each...)
		} else {
			clear(made.samples[2*at*partBlock : 2*(at+1)*partBlock])
		}
	}

	decoder, err := Open(t.Context(), bytes.NewReader(audio))
	require.NoError(t, err)
	requireAt(t, decoder, made, 500*partBlock, "first seek")

	parts := &decoder.parts[0]

	for at := range frames {
		requireAt(t, decoder, made, int64(at*partBlock+3), "later seek")
		require.Same(t, parts, &decoder.parts[0])
	}
}
