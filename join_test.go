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

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestLenRepeat checks that frames that a stream repeats do not end it, and that another stream after them does.
func TestLenRepeat(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(117, 2, frames, size)
	other := fixedStream(118, 2, 500, 2*size)

	// again returns the stream with some of its frames twice.
	again := func(from, to int) []byte {
		return slices.Concat(slices.Concat(made.frames[:to]...), made.from(from))
	}

	unknownOrRight, right := []uint64{0, frames * size}, []uint64{frames * size}

	for name, test := range map[string]struct {
		file   []byte
		totals []uint64
	}{
		"of the first frame":                  {again(0, 1), unknownOrRight},
		"of the first frame twice":            {append(slices.Clone(made.frames[0]), again(0, 1)...), unknownOrRight},
		"of a frame that was lost":            {append(slices.Concat(made.frames[:7]...), append(slices.Concat(made.frames[8:20]...), made.from(7)...)...), unknownOrRight},
		"of a frame near the start":           {again(4, 5), unknownOrRight},
		"of a frame midway":                   {again(300, 301), unknownOrRight},
		"of the last frame":                   {again(frames-1, frames), unknownOrRight},
		"of many frames":                      {again(200, 500), unknownOrRight},
		"of the last frames":                  {again(400, frames), unknownOrRight},
		"of the first frames":                 {again(0, 300), right},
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

				got := make([]int32, 2)

				for sample := int64(0); sample < length; sample += 1 + length/70 {
					require.NoError(t, decoder.Seek(t.Context(), sample))

					_, err = decoder.Read(got)
					require.NoError(t, err)
					require.Equal(t, made.samples[2*sample:2*sample+2], got, "sample %d", sample)
				}
			})
		}
	}
}

// TestLenRepeatEnd checks that a seek to the length leaves nothing to read when a stream repeats its last
// frames.
func TestLenRepeatEnd(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := fixedStream(123, 2, frames, size)

	for _, from := range []int{frames - 1, frames - 10, 400} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(made.from(0), made.from(from)...)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		require.Equal(t, int64(frames*size), length)
		require.NoError(t, decoder.Seek(t.Context(), length))

		got, err := readAll(t, decoder, 1000)
		require.Equal(t, io.EOF, err)
		assert.Empty(t, got, "frames repeated from %d", from)
	}
}

// TestLenMissingStart checks that the length ends before another stream that lacks more of its start than the
// first stream is long. Its indexes then go up from those of the first one, but its numbers go down.
func TestLenMissingStart(t *testing.T) {
	t.Parallel()

	second := fixedStream(125, 2, 90, 400).from(3)
	unmarked := variableStream(false)

	for name, first := range map[string]*madeStream{
		"after shorter blocks": fixedStream(126, 2, 10, 80),
		"after sample numbers": {frames: unmarked.frames[:5], samples: unmarked.samples[:2*(5*100+10*7)]},
	} {
		total := len(first.samples) / 2

		decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(fixedInfo(80, uint64(total)), first.from(0), second)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64(total), length, name)
	}
}

// TestLenOtherAudio checks that other audio in the place of a frame starts another stream, when no marker shows it. One
// of eight frames has to differ, since two streams can both start with silence.
func TestLenOtherAudio(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	first, other := fixedStream(134, 2, frames, size), fixedStream(135, 2, 500, size)

	quiet := audio{channels: [][]int64{make([]int64, size), make([]int64, size)}, layout: 1, bitDepth: 16}

	silence := make([][]byte, 9)

	for number := range silence {
		silence[number] = quiet.frame(uint64(number))
	}

	// after returns some silent frames of a stream and then the rest of it.
	after := func(from, to int, stream *madeStream) []byte {
		return append(slices.Concat(silence[from:to]...), stream.from(to)...)
	}

	for name, test := range map[string]struct {
		first []byte
		other []byte
		total uint64
		want  int64
	}{
		"without its first frames":     {first.from(0), other.from(7), 0, frames * size},
		"with a wrong total":           {first.from(0), other.from(7), 500 * size, frames * size},
		"with sample numbers":          {first.from(0), variableStream(true).from(10), 0, frames * size},
		"after a long gap":             {append(first.from(0), make([]byte, 200<<10)...), other.from(300), 0, frames * size},
		"after a single frame":         {first.frames[0], other.from(0), 0, size},
		"when the first lacks it":      {append(slices.Concat(first.frames[:7]...), first.from(8)...), other.from(7), 0, frames * size},
		"both start with silence":      {after(0, 3, first), after(0, 3, other), 0, frames * size},
		"both go on with silence":      {after(0, 8, first), after(1, 8, other), 0, frames * size},
		"both are silent for too long": {after(0, 9, first), after(1, 9, other), 0, 500 * size},
		"the total shows it then":      {after(0, 9, first), after(1, 9, other), frames * size, frames * size},
		"and the number 0 too":         {after(0, 9, first), after(0, 9, other), 0, frames * size},
		"repeat of the first ones":     {first.from(0), first.from(0), frames * size, frames * size},
		"repeat of silence":            {after(0, 3, first), after(0, 3, first), frames * size, frames * size},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(fixedInfo(size, test.total), test.first, test.other)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want, length, name)
	}
}

// TestLenFailure checks that a read that fails once never leads to a wrong length, whichever read it is.
func TestLenFailure(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	first, other := fixedStream(137, 2, frames, size), fixedStream(138, 2, 400, size)

	for name, audio := range map[string][]byte{
		"other":           append(first.from(0), other.from(7)...),
		"one other frame": append(first.from(0), other.frames[7]...),
		"another marker":  slices.Concat(first.from(0), fixedInfo(size, 1), other.from(7)),
		"a copy":          slices.Concat(slices.Concat(first.frames[:400]...), fixedInfo(size, 0), first.from(400)),
		"repeat":          append(slices.Concat(first.frames[:400]...), first.from(300)...),
	} {
		file := append(fixedInfo(size, 0), audio...)
		failed := 0

		for left := 1; ; left++ {
			input := &hiccupFile{Reader: bytes.NewReader(file), left: left, size: 200}

			decoder, err := Open(t.Context(), input)
			if err != nil {
				require.ErrorIs(t, err, errBroken, name)

				failed++

				continue
			}

			length, _ := decoder.Len()
			require.Equal(t, int64(frames*size), length, "%s, read %d", name, left)

			if input.left > 0 {
				break
			}
		}

		assert.Greater(t, failed, 10, name)
	}
}

// TestLenLongBlocks checks that frames that a stream repeats do not end it when its blocks are longer than its numbers
// say. Each frame then runs into the place of the next one.
func TestLenLongBlocks(t *testing.T) {
	t.Parallel()

	const frames, size = 300, 80

	made := fixedStream(139, 2, 30, size)

	for number := range uint64(frames - 30) {
		part := noise(number, 2, 2*size, 16)
		made.add(part, part.frame(30+number))
	}

	for _, repeat := range [][2]int{{35, 60}, {40, 41}, {100, 200}} {
		file := slices.Concat(fixedInfo(size, 0), slices.Concat(made.frames[:repeat[1]]...), made.from(repeat[0]))

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64((frames+1)*size), length, "frames repeated from %d to %d", repeat[0], repeat[1])
	}
}

// TestLenTail checks that telling a repeat from another stream does not read again what follows the last frame, which
// can be the zeros of a download that never finished.
func TestLenTail(t *testing.T) {
	t.Parallel()

	const most = 1 << 30

	made, tail := fixedStream(140, 2, 600, 80), make([]byte, 200*readSize)

	// reads returns how many reads Open takes for some frames and the tail.
	reads := func(audio []byte) int {
		input := &hiccupFile{Reader: bytes.NewReader(append(audio, tail...)), left: most, size: readSize}

		_, err := Open(t.Context(), input)
		require.NoError(t, err)

		return most - input.left
	}

	assert.Less(t, reads(append(made.from(0), made.frames[599]...)), reads(made.from(0))+50)
}

// TestReplaces checks which frames count as others in the place of a frame, and that only the headers of the frames
// before that place are read. The decoder then takes those frames for bytes that it passed over.
func TestReplaces(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(136, 2, 40, size)

	decoder, err := Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 30*size))

	own, start := imprint{header: decoder.position.last, crc: decoder.crc}, decoder.current
	require.Equal(t, int64(30), own.header.Number)

	audio, format, inside, after := own, own, own, own
	audio.crc++
	format.header.Decorrelation++
	inside.header.Number, inside.header.Variable = 30*size+1, true
	after.header.Number = 40

	var replaces bool

	for name, test := range map[string]struct {
		other imprint
		want  bool
	}{
		"the same frame":        {own, false},
		"other audio":           {audio, true},
		"another header":        {format, true},
		"a start inside it":     {inside, true},
		"a frame after the end": {after, false},
	} {
		require.NoError(t, decoder.Seek(t.Context(), 0))

		replaces, err = decoder.replaces(t.Context(), test.other)
		require.NoError(t, err, name)
		assert.Equal(t, test.want, replaces, name)

		if test.other != after {
			assert.Equal(t, own.header, decoder.position.last, name)
			assert.True(t, decoder.resynced, name)
		}
	}

	require.NoError(t, decoder.Seek(t.Context(), 0))

	decoder.limit.offset = start
	replaces, err = decoder.replaces(t.Context(), audio)
	require.NoError(t, err)
	assert.False(t, replaces, "a frame after the limit")

	// A header alone can have any number.
	copy(made.frames[3], made.frames[35][:own.header.Size])

	decoder, err = Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)

	replaces, err = decoder.replaces(t.Context(), audio)
	require.NoError(t, err)
	assert.False(t, replaces, "a damaged frame before it")

	replaces, err = decoder.replaces(t.Context(), audio)
	require.NoError(t, err)
	assert.True(t, replaces, "after that frame")
}

// TestCopied checks that a read error inside STREAMINFO is given before the marker is taken for one of another stream,
// and that the search goes on after a copy only. It then goes on over a marker in the metadata of the copy, up to the
// next whole frame.
func TestCopied(t *testing.T) {
	t.Parallel()

	made, info := fixedStream(145, 2, 25, 80), embedded(fixedInfo(80, 7), make([]byte, 50))
	file := append(slices.Clone(info), made.from(0)...)

	decoder := &Decoder{source: *newSource(&hiccupFile{Reader: bytes.NewReader(file), left: 2, size: 20})}
	decoder.source.markers = 0

	_, err := decoder.nextHeader(t.Context(), unknown)
	require.ErrorIs(t, err, errMarker)
	assert.Equal(t, 20, decoder.source.buffer.Len(), "a decoder without a start reads no further")

	blocks, err := metadata.Read(bytes.NewReader(file))
	require.NoError(t, err)

	decoder.streamInfo.Channels = 1

	_, err = decoder.nextHeader(t.Context(), unknown)
	require.ErrorIs(t, err, errBroken)

	_, err = decoder.nextHeader(t.Context(), unknown)
	require.ErrorIs(t, err, errMarker)

	decoder.streamInfo = blocks.StreamInfo

	_, err = decoder.nextHeader(t.Context(), unknown)
	require.NoError(t, err)

	file = slices.Concat(info, slices.Concat(made.frames[:10]...), info, slices.Concat(made.frames[10:20]...), fixedInfo(80, 8), made.from(20))

	decoder, err = Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	decoder.source.markers = 0

	for range 19 {
		require.NoError(t, decoder.nextFrame(t.Context(), unknown))
		require.NoError(t, decoder.end)
	}

	require.NoError(t, decoder.nextFrame(t.Context(), unknown))
	require.ErrorIs(t, decoder.end, errMarker, "a marker after a whole frame counts again")

	decoder.source.afterCopy = true
	decoder.moveTo(decoder.audio)
	assert.False(t, decoder.source.afterCopy, "after a move")

	file = slices.Concat(info, slices.Concat(made.frames[:10]...), info, made.from(10))

	decoder, err = Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(25*80), length)
}
