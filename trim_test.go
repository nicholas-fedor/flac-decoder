// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// readsOf returns how many reads Open takes.
//
// Parameters:
//   - t: the test.
//   - file: the file.
//   - size: the most bytes that one read gives.
//
// Returns:
//   - int: the number of reads.
func readsOf(t *testing.T, file []byte, size int) int {
	t.Helper()

	const most = 1 << 30

	input := &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: most, Size: size}

	_, err := Open(t.Context(), input)
	require.NoError(t, err)

	return most - input.Left
}

// requireReadErrors checks that Open gives the error of every read that fails, one at a time.
//
// Parameters:
//   - t: the test.
//   - file: the file.
func requireReadErrors(t *testing.T, file []byte) {
	t.Helper()

	for left := 1; ; left++ {
		input := &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: left, Size: flactest.ReadSize}

		_, err := Open(t.Context(), input)
		if input.Left > 0 {
			require.NoError(t, err)

			return
		}

		require.ErrorIs(t, err, flactest.ErrBroken, "read %d", left)
	}
}

// TestLenRepeat checks that frames that a stream repeats do not end it, and that another stream after them does.
func TestLenRepeat(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other := flactest.FixedRecording(117, 2, frames, size), flactest.FixedRecording(118, 2, 500, 2*size)

	// again returns the stream with some of its frames twice.
	again := func(from, to int) []byte {
		return append(made.Part(0, to), made.From(from)...)
	}

	// Each of these frames comes before the last one.
	down := slices.Clone(made.Frames[6:21])
	slices.Reverse(down)

	// The stream goes back by 50 frames in seven places.
	often := made.Part(0, 66)
	for at := range 7 {
		often = append(often, made.Part(66*at+16, 66*at+132)...)
	}

	unknownOrRight, right := []uint64{0, frames * size}, []uint64{frames * size}

	for name, test := range map[string]struct {
		file   []byte
		totals []uint64
	}{
		"of the first frame":                  {again(0, 1), unknownOrRight},
		"of the first frame twice":            {append(slices.Clone(made.Frames[0]), again(0, 1)...), unknownOrRight},
		"of a frame that was lost":            {slices.Concat(made.Part(0, 7), made.Part(8, 20), made.From(7)), unknownOrRight},
		"of a frame near the start":           {again(4, 5), unknownOrRight},
		"of a frame midway":                   {again(300, 301), unknownOrRight},
		"of many frames":                      {again(200, 500), unknownOrRight},
		"of the last frames":                  {again(400, frames), unknownOrRight},
		"of the first frames":                 {again(0, 300), right},
		"of two parts at the end":             {slices.Concat(made.From(0), made.Part(100, 200), made.Part(50, 80)), unknownOrRight},
		"of a lower part after a higher one":  {slices.Concat(made.From(0), made.From(400), made.Part(100, 200)), unknownOrRight},
		"of one part five times at the end":   {append(made.From(0), bytes.Repeat(made.Part(545, 580), 5)...), unknownOrRight},
		"of ever lower frames at the end":     {append(made.From(0), slices.Concat(down...)...), unknownOrRight},
		"in many places before another":       {slices.Concat(often, made.From(478), other.From(0)), unknownOrRight},
		"before another stream":               {append(again(200, 300), other.From(0)...), unknownOrRight},
		"before one without its first frames": {append(again(200, 300), other.From(3)...), right},
		"before one with sample numbers":      {append(again(200, 300), flactest.VariableRecording(true).From(10)...), unknownOrRight},
	} {
		for _, total := range test.totals {
			t.Run(fmt.Sprintf("%s with total %d", name, total), func(t *testing.T) {
				t.Parallel()

				decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, total), test.file...)))
				require.NoError(t, err)

				length, _ := decoder.Len()
				require.Equal(t, int64(frames*size), length)

				for sample := int64(0); sample < length; sample += 1 + length/70 {
					requireAt(t, decoder, made, sample, name)
				}
			})
		}
	}
}

// TestLenRepeatEnd checks the length of a stream that ends with a repeat, and what is left to read after it. That is
// only what follows the stream when the repeat goes up to its last frame.
func TestLenRepeatEnd(t *testing.T) {
	t.Parallel()

	const frames, size = 440, 80

	made, other := flactest.FixedRecording(123, 2, frames, size), flactest.FixedRecording(124, 2, 600, size)

	for _, repeat := range [][2]int{{439, 440}, {300, 440}, {438, 439}, {400, 439}, {380, 400}, {100, 200}, {20, 30}, {7, 8}} {
		from, to := repeat[0], repeat[1]
		audio := slices.Concat(made.Frames, made.Frames[from:to])
		pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, frames*size), audio...)

		left := made.Samples[2*size*from : 2*size*to]
		if to == frames {
			left = nil
		}

		for name, test := range map[string]struct {
			file []byte
			left []int32
		}{
			"bare":                  {slices.Concat(audio...), left},
			"ogg":                   {slices.Concat(pages...), left},
			"before a short stream": {slices.Concat(slices.Concat(audio...), other.Frames[0]), slices.Concat(left, other.Samples[:2*size])},
			"before a long stream":  {slices.Concat(slices.Concat(audio...), other.From(0)), slices.Concat(left, other.Samples)},
		} {
			decoder, err := Open(t.Context(), bytes.NewReader(test.file))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(frames*size), length, "%s, %v", name, repeat)
			require.NoError(t, decoder.Seek(t.Context(), length))

			got := play(decoder)
			require.Equal(t, io.EOF, got.end)
			assert.True(t, slices.Equal(test.left, got.samples), "%s, %v", name, repeat)
		}
	}
}

// TestLenDamagedEnd checks that the length counts damaged frames at the end of a stream. Open has to go through every
// header here because of a repeat, or because of an unmarked stream without its first frames.
func TestLenDamagedEnd(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other := flactest.FixedRecording(224, 2, frames, size), flactest.FixedRecording(225, 2, 900, size)

	last := flactest.Damaged(made.Frames[frames-1])

	// Only the header of the last frame shows that the one before it is missing.
	two := append(make([]byte, len(made.Frames[frames-2])), last...)

	for name, audio := range map[string][]byte{
		"after a repeat":                   slices.Concat(made.Part(0, 300), made.Part(100, frames-1), last),
		"two frames after a repeat":        slices.Concat(made.Part(0, 300), made.Part(100, frames-2), two),
		"before a repeat":                  slices.Concat(made.Part(0, frames-1), last, made.Part(100, 200)),
		"two frames before a repeat":       slices.Concat(made.Part(0, frames-2), two, made.Part(100, 200)),
		"before another stream":            slices.Concat(made.Part(0, frames-2), two, other.From(7)),
		"between a repeat and a marker":    slices.Concat(made.Part(0, 300), made.Part(100, frames-2), two, flactest.FixedInfo(size, 0), other.From(0)),
		"between a repeat and zeros":       slices.Concat(made.Part(0, 300), made.Part(100, frames-2), two, make([]byte, 100<<10)),
		"between a repeat and other audio": slices.Concat(made.Part(0, 300), made.Part(100, frames-2), two, other.From(7)),
	} {
		for _, total := range []uint64{0, frames * size} {
			decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, total), audio...)))
			require.NoError(t, err)

			length, _ := decoder.Len()
			assert.Equal(t, int64(frames*size), length, "%s with total %d", name, total)
		}
	}
}

// TestLenDamagedNeighbor checks that damaged frames at the start of another stream do not count when the length in
// STREAMINFO ends before them. The other stream has no marker and lacks its first frames.
func TestLenDamagedNeighbor(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other := flactest.FixedRecording(226, 2, frames, size), flactest.FixedRecording(227, 2, frames+1, size)

	file := slices.Concat(flactest.FixedInfo(size, frames*size), made.From(0), flactest.Damaged(other.Frames[frames]), other.From(7))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(frames*size), length)
}

// TestLenMidway checks that Open reads only parts of a stream that starts midway. Its numbers count samples, which only
// the second frame shows.
func TestLenMidway(t *testing.T) {
	t.Parallel()

	const frames, before, size = 3000, 400, 80

	made := &flactest.Recording{Frames: nil, Samples: nil}
	for number := range uint64(frames) {
		part := flactest.Noise(number, 2, size, 16)
		made.Add(part, part.Header((before+number)*size))
	}

	file := made.From(0)

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64((before+frames)*size), length)
	assert.Less(t, readsOf(t, file, 1000), len(file)/1000/2)
}

// TestLenWork checks that Open does not go through a file again and again, although the numbers go down at every frame,
// or a few frames of a second stream come before a third.
//
// It checks the context at least once for each header that it reads.
func TestLenWork(t *testing.T) {
	t.Parallel()

	const frames = 6000

	down := &flactest.Recording{Frames: nil, Samples: nil}
	for at := range uint64(frames) {
		part := flactest.Noise(at, 1, 16, 8)
		down.Add(part, part.Header(frames-at))
	}

	first, second, third := flactest.FixedRecording(162, 1, frames, 16), flactest.FixedRecording(163, 1, 50, 16), flactest.FixedRecording(164, 1, 2*frames, 16)

	for name, audio := range map[string][][]byte{
		"numbers that go down": down.Frames,
		"three streams":        slices.Concat(first.Frames, second.Frames[5:], third.Frames),
	} {
		file := slices.Concat(flactest.FixedInfo(16, 0), slices.Concat(audio...))

		_, err := Open(&endingContext{Context: t.Context(), checks: len(audio)}, bytes.NewReader(file))
		require.NoError(t, err, name)
	}
}

// TestInspect checks that a look at every header leaves the scope as it was.
func TestInspect(t *testing.T) {
	t.Parallel()

	_, audio := strays{600, 300, 10, 285, 80}.parts()

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	decoder.walk.Position.Found, decoder.walk.Position.Proven = 0, false
	before := decoder.walk.Position.Scope

	found, err := decoder.inspect(t.Context())
	require.NoError(t, err)

	assert.Len(t, found.stretches, 3)
	assert.Equal(t, before, decoder.walk.Position.Scope)
	assert.Equal(t, before.Start.Offset, decoder.walk.Current())
}

// TestLenTail checks that telling a repeat from another stream does not read again what follows the last frame, which
// can be the zeros of a download that never finished.
func TestLenTail(t *testing.T) {
	t.Parallel()

	made, tail := flactest.FixedRecording(140, 2, 600, 80), make([]byte, 200*flactest.ReadSize)
	repeated := append(made.From(0), made.Frames[599]...)

	assert.Less(t, readsOf(t, append(repeated, tail...), flactest.ReadSize), readsOf(t, append(made.From(0), tail...), flactest.ReadSize)+50)
}

// TestLenBrokenPage checks the length of an Ogg file whose first whole frame starts in a damaged page. The frame goes on
// in a page of another stream, so the search for the length does not find it again.
func TestLenBrokenPage(t *testing.T) {
	t.Parallel()

	const size, other, long = 80, 100, 160

	first := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, size), flactest.Noise(200, 2, size, 16).Frame(0))
	second := flactest.OggStream{Segments: 3, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(other, 0), flactest.FixedRecording(201, 2, 30, other).Frames...)

	// The first frame is gone, and the start of the second stream with it.
	left := slices.Concat(second[1:]...)[other:]
	lost := make([]byte, len(first[1])+len(second[0])+other)

	// Here the length in STREAMINFO ends inside the only whole frame. A damaged one starts in the page where it ends.
	short, frames := flactest.FixedInfo(long, size), [][]byte{flactest.Noise(202, 2, long, 16).Frame(0), flactest.Damaged(flactest.Noise(203, 2, long, 16).Frame(1))}
	broken := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(short, frames...)[:2]
	later := flactest.OggStream{Segments: 2, Serial: flactest.LaterSerial}.Pages(short, frames...)[2:]

	// The CRC of the page does not match.
	broken[1][22] ^= 1

	for name, file := range map[string][]byte{
		"a lost start":     slices.Concat(first[0], lost, left),
		"a length too low": slices.Concat(slices.Concat(broken...), slices.Concat(later...)),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)
		require.LessOrEqual(t, decoder.walk.Position.Limit.Offset, decoder.walk.First(), name)

		length, known := decoder.Len()
		assert.True(t, known, name)

		for _, sample := range []int64{0, length / 2, length} {
			require.NoError(t, decoder.Seek(t.Context(), sample), name)
			assert.Equal(t, sample, decoder.Position(), name)
		}
	}
}

// TestLenCutFormat checks that Open does not read every header when a stream of another format comes after a cut one,
// with its marker or without.
func TestLenCutFormat(t *testing.T) {
	t.Parallel()

	const size, read = 80, 200

	start := append(flactest.FixedInfo(size, 600*size), flactest.FixedRecording(181, 2, 500, size).From(0)...)
	audio, marker := flactest.FixedRecording(182, 1, 300, size).From(0), flactest.FixedInfo(size, 0)

	// The marker itself takes a read or two more.
	fewest := readsOf(t, slices.Concat(start, audio), read)
	assert.Less(t, readsOf(t, slices.Concat(start, marker, audio), read), fewest+20)
}
