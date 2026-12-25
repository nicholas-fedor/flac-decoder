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

	input := &hiccupFile{Reader: bytes.NewReader(file), left: most, size: size}

	_, err := Open(t.Context(), input)
	require.NoError(t, err)

	return most - input.left
}

// TestLenRepeat checks that frames that a stream repeats do not end it, and that another stream after them does.
func TestLenRepeat(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made, other := fixedStream(117, 2, frames, size), fixedStream(118, 2, 500, 2*size)

	// part returns some frames of the stream.
	part := func(from, to int) []byte {
		return slices.Concat(made.frames[from:to]...)
	}

	// again returns the stream with some of its frames twice.
	again := func(from, to int) []byte {
		return append(part(0, to), made.from(from)...)
	}

	// Each of these frames comes before the last one.
	down := slices.Clone(made.frames[6:21])
	slices.Reverse(down)

	// The stream goes back by 50 frames in seven places.
	often := part(0, 66)
	for at := range 7 {
		often = append(often, part(66*at+16, 66*at+132)...)
	}

	unknownOrRight, right := []uint64{0, frames * size}, []uint64{frames * size}

	for name, test := range map[string]struct {
		file   []byte
		totals []uint64
	}{
		"of the first frame":                  {again(0, 1), unknownOrRight},
		"of the first frame twice":            {append(slices.Clone(made.frames[0]), again(0, 1)...), unknownOrRight},
		"of a frame that was lost":            {slices.Concat(part(0, 7), part(8, 20), made.from(7)), unknownOrRight},
		"of a frame near the start":           {again(4, 5), unknownOrRight},
		"of a frame midway":                   {again(300, 301), unknownOrRight},
		"of many frames":                      {again(200, 500), unknownOrRight},
		"of the last frames":                  {again(400, frames), unknownOrRight},
		"of the first frames":                 {again(0, 300), right},
		"of two parts at the end":             {slices.Concat(made.from(0), part(100, 200), part(50, 80)), unknownOrRight},
		"of a lower part after a higher one":  {slices.Concat(made.from(0), made.from(400), part(100, 200)), unknownOrRight},
		"of one part five times at the end":   {append(made.from(0), bytes.Repeat(part(545, 580), 5)...), unknownOrRight},
		"of ever lower frames at the end":     {append(made.from(0), slices.Concat(down...)...), unknownOrRight},
		"in many places before another":       {slices.Concat(often, made.from(478), other.from(0)), unknownOrRight},
		"before another stream":               {append(again(200, 300), other.from(0)...), unknownOrRight},
		"before one without its first frames": {append(again(200, 300), other.from(3)...), right},
		"before one with sample numbers":      {append(again(200, 300), variableStream(true).from(10)...), unknownOrRight},
	} {
		for _, total := range test.totals {
			t.Run(fmt.Sprintf("%s with total %d", name, total), func(t *testing.T) {
				t.Parallel()

				decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, total), test.file...)))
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

	made, other := fixedStream(123, 2, frames, size), fixedStream(124, 2, 600, size)

	for _, repeat := range [][2]int{{439, 440}, {300, 440}, {438, 439}, {400, 439}, {380, 400}, {100, 200}, {20, 30}, {7, 8}} {
		from, to := repeat[0], repeat[1]
		audio := slices.Concat(made.frames, made.frames[from:to])
		pages := flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(fixedInfo(size, frames*size), audio...)

		left := made.samples[2*size*from : 2*size*to]
		if to == frames {
			left = nil
		}

		for name, test := range map[string]struct {
			file []byte
			left []int32
		}{
			"bare":                  {slices.Concat(audio...), left},
			"ogg":                   {slices.Concat(pages...), left},
			"before a short stream": {slices.Concat(slices.Concat(audio...), other.frames[0]), slices.Concat(left, other.samples[:2*size])},
			"before a long stream":  {slices.Concat(slices.Concat(audio...), other.from(0)), slices.Concat(left, other.samples)},
		} {
			decoder, err := Open(t.Context(), bytes.NewReader(test.file))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(frames*size), length, "%s, %v", name, repeat)
			require.NoError(t, decoder.Seek(t.Context(), length))

			got := play(t, decoder)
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

	made, other := fixedStream(224, 2, frames, size), fixedStream(225, 2, 900, size)

	// part returns some frames of the stream.
	part := func(from, to int) []byte {
		return slices.Concat(made.frames[from:to]...)
	}

	last := damaged(made.frames[frames-1])

	// Only the header of the last frame shows that the one before it is missing.
	two := append(make([]byte, len(made.frames[frames-2])), last...)

	for name, audio := range map[string][]byte{
		"after a repeat":                   slices.Concat(part(0, 300), part(100, frames-1), last),
		"two frames after a repeat":        slices.Concat(part(0, 300), part(100, frames-2), two),
		"before a repeat":                  slices.Concat(part(0, frames-1), last, part(100, 200)),
		"two frames before a repeat":       slices.Concat(part(0, frames-2), two, part(100, 200)),
		"before another stream":            slices.Concat(part(0, frames-2), two, other.from(7)),
		"between a repeat and a marker":    slices.Concat(part(0, 300), part(100, frames-2), two, fixedInfo(size, 0), other.from(0)),
		"between a repeat and zeros":       slices.Concat(part(0, 300), part(100, frames-2), two, make([]byte, 100<<10)),
		"between a repeat and other audio": slices.Concat(part(0, 300), part(100, frames-2), two, other.from(7)),
	} {
		for _, total := range []uint64{0, frames * size} {
			decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, total), audio...)))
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

	made, other := fixedStream(226, 2, frames, size), fixedStream(227, 2, frames+1, size)

	file := slices.Concat(fixedInfo(size, frames*size), made.from(0), damaged(other.frames[frames]), other.from(7))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(frames*size), length)
}

// TestLenManyStreams checks a file of many short streams, in which a repeated look at a few frames finds them one by
// one. Zeros after each frame give the streams a size at which each look finds a later start than the first one.
func TestLenManyStreams(t *testing.T) {
	t.Parallel()

	const size = 80

	quiet := audio{channels: [][]int64{make([]int64, size)}, layout: 0, bitDepth: 16}
	file, room := fixedInfo(size, 0), 39200

	for _, frames := range []int{11, 22, 42, 79, 150, 284, 536, 1013, 1913, 2500, 2500, 2500, 2500, 2500, 2500} {
		for number := range uint64(frames) {
			made := quiet.header(number).Frame(make([]byte, 3))
			file = append(append(file, made...), make([]byte, max(0, room/frames-len(made)))...)
		}

		room = 11445
	}

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(11*size), length)
}

// TestLenMidway checks that Open reads only parts of a stream that starts midway. Its numbers count samples, which only
// the second frame shows.
func TestLenMidway(t *testing.T) {
	t.Parallel()

	const frames, before, size = 3000, 400, 80

	made := &madeStream{frames: nil, samples: nil}
	for number := range uint64(frames) {
		part := noise(number, 2, size, 16)
		made.add(part, part.frame((before+number)*size))
	}

	file := made.from(0)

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

	down := &madeStream{frames: nil, samples: nil}
	for at := range uint64(frames) {
		part := noise(at, 1, 16, 8)
		down.add(part, part.frame(frames-at))
	}

	first, second, third := fixedStream(162, 1, frames, 16), fixedStream(163, 1, 50, 16), fixedStream(164, 1, 2*frames, 16)

	for name, audio := range map[string][][]byte{
		"numbers that go down": down.frames,
		"three streams":        slices.Concat(first.frames, second.frames[5:], third.frames),
	} {
		file := slices.Concat(fixedInfo(16, 0), slices.Concat(audio...))

		_, err := Open(&endingContext{Context: t.Context(), checks: len(audio)}, bytes.NewReader(file))
		require.NoError(t, err, name)
	}
}

// TestInspect checks that a look at every header leaves the limits and what the numbers count as they were.
func TestInspect(t *testing.T) {
	t.Parallel()

	_, audio := strays{600, 300, 10, 285, 80}.parts()

	decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(partBlock, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	decoder.position.found, decoder.position.proven = 0, false
	limit, start := decoder.limit, decoder.audio

	found, err := decoder.inspect(t.Context(), decoder.limit)
	require.NoError(t, err)

	assert.Len(t, found.stretches, 3)
	assert.Equal(t, limit, decoder.limit)
	assert.Equal(t, start, decoder.audio)
	assert.Equal(t, start.offset, decoder.current)
	assert.Zero(t, decoder.position.found)
	assert.False(t, decoder.position.proven)
}

// TestLenTail checks that telling a repeat from another stream does not read again what follows the last frame, which
// can be the zeros of a download that never finished.
func TestLenTail(t *testing.T) {
	t.Parallel()

	made, tail := fixedStream(140, 2, 600, 80), make([]byte, 200*readSize)
	repeated := append(made.from(0), made.frames[599]...)

	assert.Less(t, readsOf(t, append(repeated, tail...), readSize), readsOf(t, append(made.from(0), tail...), readSize)+50)
}

// TestLenFewStreams checks that Open reads only parts of a file in which three streams follow each other, with markers
// between them and without.
func TestLenFewStreams(t *testing.T) {
	t.Parallel()

	const frames, size, readSize = 2000, 80, 1000

	first, others := fixedStream(198, 2, frames, size), make([][]byte, 0, 2)
	for seed := range uint64(2) {
		others = append(others, fixedStream(199+seed, 2, frames, size).from(0))
	}

	for name, start := range map[string][]byte{"marked": fixedInfo(size, 1), "unmarked": nil} {
		file := slices.Concat(fixedInfo(size, 0), first.from(0), start, others[0], start, others[1])

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
		assert.Less(t, readsOf(t, file, readSize), len(file)/readSize/4, name)
	}
}

// TestLenBrokenPage checks the length of an Ogg file whose first whole frame starts in a damaged page. The frame goes on
// in a page of another stream, so the search for the length does not find it again.
func TestLenBrokenPage(t *testing.T) {
	t.Parallel()

	const size, other, long = 80, 100, 160

	first := flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(fixedInfo(size, size), noise(200, 2, size, 16).frame(0))
	second := flactest.OggStream{Segments: 3, Serial: laterSerial}.Pages(fixedInfo(other, 0), fixedStream(201, 2, 30, other).frames...)

	// The first frame is gone, and the start of the second stream with it.
	left := slices.Concat(second[1:]...)[other:]
	lost := make([]byte, len(first[1])+len(second[0])+other)

	// Here the length in STREAMINFO ends inside the only whole frame. A damaged one starts in the page where it ends.
	short, frames := fixedInfo(long, size), [][]byte{noise(202, 2, long, 16).frame(0), damaged(noise(203, 2, long, 16).frame(1))}
	broken := flactest.OggStream{Segments: 2, Serial: flacSerial}.Pages(short, frames...)[:2]
	later := flactest.OggStream{Segments: 2, Serial: laterSerial}.Pages(short, frames...)[2:]

	// The CRC of the page does not match.
	broken[1][22] ^= 1

	for name, file := range map[string][]byte{
		"a lost start":     slices.Concat(first[0], lost, left),
		"a length too low": slices.Concat(slices.Concat(broken...), slices.Concat(later...)),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)
		require.LessOrEqual(t, decoder.limit.offset, decoder.first, name)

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

	start := append(fixedInfo(size, 600*size), fixedStream(181, 2, 500, size).from(0)...)
	audio, marker := fixedStream(182, 1, 300, size).from(0), fixedInfo(size, 0)

	// The marker itself takes a read or two more.
	fewest := readsOf(t, slices.Concat(start, audio), read)
	assert.Less(t, readsOf(t, slices.Concat(start, marker, audio), read), fewest+20)
}
