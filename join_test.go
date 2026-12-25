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
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestLenOtherAudio checks that other audio in the place of a frame starts another stream, when no marker shows it. One
// of eight frames has to differ, since two streams can both start with silence.
func TestLenOtherAudio(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	first, other := fixedStream(134, 2, frames, size), fixedStream(135, 2, 700, size)

	third := fixedStream(119, 2, 700, size).from(0)

	// The indexes of this stream go up from those of a short one, but its numbers go down.
	late := fixedStream(125, 2, 90, 400).from(3)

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
		"with unmarked sample numbers": {first.from(0), variableStream(false).from(3), 0, frames * size},
		"all of those after one frame": {first.frames[0], variableStream(false).from(0), 0, size},
		"after shorter blocks":         {slices.Concat(first.frames[:10]...), late, 10 * size, 10 * size},
		"after sample numbers":         {slices.Concat(variableStream(false).frames[:5]...), late, 570, 570},
		"after a long gap":             {append(first.from(0), make([]byte, 200<<10)...), other.from(300), 0, frames * size},
		"after a single frame":         {first.frames[0], other.from(0), 0, size},
		"a few frames before a third":  {slices.Concat(first.frames[:200]...), append(slices.Concat(other.frames[190:250]...), third...), 0, 200 * size},
		"when the first lacks it":      {append(slices.Concat(first.frames[:7]...), first.from(8)...), other.from(7), 0, frames * size},
		"both start with silence":      {after(0, 3, first), after(0, 3, other), 0, frames * size},
		"both go on with silence":      {after(0, 8, first), after(1, 8, other), 0, frames * size},
		"both are silent for too long": {after(0, 9, first), after(1, 9, other), 0, 700 * size},
		"the total shows it then":      {after(0, 9, first), after(1, 9, other), frames * size, frames * size},
		"and the number 0 too":         {after(0, 9, first), after(0, 9, other), 0, frames * size},
		"and with a wrong total":       {after(0, 9, first), after(0, 9, other), 500 * size, frames * size},
		"repeat of the first ones":     {first.from(0), first.from(0), frames * size, frames * size},
		"repeat of silence":            {after(0, 3, first), after(0, 3, first), frames * size, frames * size},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(fixedInfo(size, test.total), test.first, test.other)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want, length, name)
	}
}

// TestLenFailure checks that a read that fails once always gives an error, whichever read it is and whether STREAMINFO
// has the length or not.
func TestLenFailure(t *testing.T) {
	t.Parallel()

	const frames, size = 300, 80

	first, other := fixedStream(137, 2, frames, size), fixedStream(138, 2, 200, size)

	// The stream goes back right after the last of these frames, which is a foreign one.
	back := append(slices.Concat(first.frames[:50]...), noise(173, 2, size, 16).frame(900)...)

	for name, audio := range map[string][]byte{
		"one other frame": append(first.from(0), other.frames[7]...),
		"another marker":  slices.Concat(first.from(0), fixedInfo(size, 1), other.from(7)),
		"a copy":          slices.Concat(slices.Concat(first.frames[:200]...), fixedInfo(size, 0), first.from(200)),
		"repeat":          append(slices.Concat(first.frames[:200]...), first.from(150)...),
		"foreign frames":  slices.Concat(back, first.from(10)),
		"those and other": slices.Concat(back, first.from(10), other.from(7)),
		"foreign end":     slices.Concat(slices.Concat(first.frames[:250]...), noise(173, 2, size, 16).frame(frames-1), first.from(250), first.frames[10]),
	} {
		for _, total := range []uint64{0, frames * size} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				file := append(fixedInfo(size, total), audio...)
				failed := 0

				for left := 1; ; left++ {
					input := &hiccupFile{Reader: bytes.NewReader(file), left: left, size: 400}

					decoder, err := Open(t.Context(), input)
					if err != nil {
						require.ErrorIs(t, err, errBroken)

						failed++

						continue
					}

					require.Positive(t, input.left, "read %d failed without an error", left)

					length, _ := decoder.Len()
					require.Equal(t, int64(frames*size), length)

					break
				}

				assert.Greater(t, failed, 10)
			})
		}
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

// TestCompare checks the comparison of two stretches whose numbers count samples, in a file whose first stream counts
// frames. One of eight frames has to differ, and frames that one of the two lacks show nothing.
func TestCompare(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(188, 2, 40, size)

	// counted returns twelve frames that count samples, with other audio in one of them.
	counted := func(changed uint64) [][]byte {
		run := make([][]byte, 0, 12)

		for number := range uint64(12) {
			seed := 200 + number
			if number == changed {
				seed = 300
			}

			run = append(run, noise(seed, 2, size, 16).frame((100+number)*size))
		}

		return run
	}

	for name, test := range map[string]struct {
		again [][]byte
		want  likeness
	}{
		"the same":               {counted(unknown), likenessSame},
		"another eighth":         {counted(7), likenessOther},
		"another ninth":          {counted(8), likenessSame},
		"without the first ones": {counted(unknown)[3:], likenessSame},
		"other after a lost one": {slices.Concat(counted(5)[:3], counted(5)[4:]), likenessOther},
	} {
		audio := slices.Concat(made.frames[:20], counted(unknown), made.frames[:1], test.again)

		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, 0), slices.Concat(audio...)...)))
		require.NoError(t, err)

		decoder.limit = place{offset: unknown, sample: unknown}

		found, err := decoder.stretches(t.Context())
		require.NoError(t, err)

		require.GreaterOrEqual(t, len(found.stretches), 4, name)

		shown, err := decoder.compare(t.Context(), &found.stretches[len(found.stretches)-1], &found.stretches[1])
		require.NoError(t, err)
		assert.Equal(t, test.want, shown, name)
	}
}

// TestLenDamagedRepeat checks the length when the numbers go back to frames that are all damaged where they came first.
// The whole frames after those can still show a repeat. They do not show another stream, since they can be foreign.
func TestLenDamagedRepeat(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := fixedStream(192, 2, 600, size), fixedStream(193, 2, 600, size)

	start := slices.Clone(made.frames[:200])
	for at := range maxCompared + 2 {
		start[100+at] = damaged(start[100+at])
	}

	foreign := slices.Clone(other.frames[:260])
	for at := range maxCompared {
		foreign[160+at] = damaged(foreign[160+at])
	}

	for name, test := range map[string]struct {
		audio [][]byte
		// total is the number of frames by the length in STREAMINFO.
		total uint64
		want  int64
	}{
		"a repeat":       {slices.Concat(start, made.frames[100:]), 300, 600},
		"another stream": {slices.Concat(start, other.frames[100:]), 300, 200},
		"foreign frames": {slices.Concat(made.frames[:160], foreign[160:], made.frames[160:500]), 500, 500},
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(size, test.total*size), slices.Concat(test.audio...)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, test.want*size, length, name)
	}
}

// TestReach checks where the decoder comes to for a sample, and that it reads only the headers of the frames before it.
// The decoder then takes those frames for bytes that it passed over.
func TestReach(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(136, 2, 40, size)

	decoder, err := Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 30*size))

	own, start := decoder.position.last, decoder.current
	require.Equal(t, int64(30), own.Number)

	var found bool

	for sample, want := range map[int64]bool{30 * size: true, 30*size + 1: true, 31*size - 1: true, 40 * size: false} {
		require.NoError(t, decoder.Seek(t.Context(), 0))

		found, err = decoder.reach(t.Context(), sample)
		require.NoError(t, err)
		assert.Equal(t, want, found, "sample %d", sample)

		if want {
			assert.Equal(t, own, decoder.position.last)
			assert.True(t, decoder.resynced)
		}
	}

	require.NoError(t, decoder.Seek(t.Context(), 0))

	decoder.limit.offset = start
	found, err = decoder.reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.False(t, found, "a frame after the limit")

	// A header alone can have any number.
	copy(made.frames[3], made.frames[35][:own.Size])

	decoder, err = Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)

	found, err = decoder.reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.False(t, found, "a damaged frame before it")

	found, err = decoder.reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.True(t, found, "after that frame")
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

	decoder.source.afterMarker = true
	decoder.moveTo(decoder.audio)
	assert.False(t, decoder.source.afterMarker, "after a move")
}

// TestLenNativeThenOgg checks that an Ogg file right after a native stream starts another stream. The first whole frame
// has a higher number than those of the native one, so only the marker in the first page shows that.
func TestLenNativeThenOgg(t *testing.T) {
	t.Parallel()

	native := fixedStream(194, 2, 3, 100)
	pages := flactest.OggStream{Segments: 32, Serial: flacSerial}.Pages(fixedInfo(80, 0), fixedStream(195, 2, 60, 80).frames...)
	clear(pages[1][184:2041])

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(fixedInfo(100, 0), native.from(0), slices.Concat(pages...))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(3*100), length)
}

// TestLenLateMarker checks that a marker so close to the end of the file that no STREAMINFO fits after it does not hide
// the last frame. The foreign frames make Open read every header.
func TestLenLateMarker(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 4

	made, foreign := fixedStream(183, 2, frames, size), fixedStream(185, 2, frames, size)
	marker := fixedInfo(size, 0)[:8]

	require.Less(t, len(marker)+len(made.frames[frames-1]), startSize)

	for name, test := range map[string]struct {
		// total is the number of frames by the length in STREAMINFO.
		total uint64
		whole int
		from  int
	}{
		"between two frames":  {total: frames, whole: frames - 1, from: 302},
		"in place of a frame": {total: frames, whole: frames - 2, from: 302},
		"in a cut stream":     {total: frames + 100, whole: frames - 1, from: 303},
	} {
		audio := slices.Concat(made.frames[:300], foreign.frames[300:303], made.frames[test.from:test.whole], [][]byte{marker, made.frames[frames-1]})
		file := append(fixedInfo(size, test.total*size), slices.Concat(audio...)...)

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}
