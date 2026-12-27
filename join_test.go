// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestLenFailure checks that a read that fails once always gives an error, whichever read it is and whether STREAMINFO
// has the length or not.
func TestLenFailure(t *testing.T) {
	t.Parallel()

	const frames, size = 300, 80

	first, other := flactest.FixedRecording(137, 2, frames, size), flactest.FixedRecording(138, 2, 200, size)

	// The stream goes back right after the last of these frames, which is a foreign one.
	back := append(first.Part(0, 50), flactest.Noise(173, 2, size, 16).Frame(900)...)

	for name, audio := range map[string][]byte{
		"one other frame": append(first.From(0), other.Frames[7]...),
		"another marker":  slices.Concat(first.From(0), flactest.FixedInfo(size, 1), other.From(7)),
		"a copy":          slices.Concat(first.Part(0, 200), flactest.FixedInfo(size, 0), first.From(200)),
		"repeat":          append(first.Part(0, 200), first.From(150)...),
		"foreign frames":  slices.Concat(back, first.From(10)),
		"those and other": slices.Concat(back, first.From(10), other.From(7)),
		"foreign end":     slices.Concat(first.Part(0, 250), flactest.Noise(173, 2, size, 16).Frame(frames-1), first.From(250), first.Frames[10]),
	} {
		for _, total := range []uint64{0, frames * size} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				file := append(flactest.FixedInfo(size, total), audio...)
				failed := 0

				for left := 1; ; left++ {
					input := &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: left, Size: 400}

					decoder, err := Open(t.Context(), input)
					if err != nil {
						require.ErrorIs(t, err, flactest.ErrBroken)

						failed++

						continue
					}

					require.Positive(t, input.Left, "read %d failed without an error", left)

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

	made := flactest.FixedRecording(139, 2, 30, size)

	for number := range uint64(frames - 30) {
		part := flactest.Noise(number, 2, 2*size, 16)
		made.Add(part, part.Header(30+number))
	}

	for _, repeat := range [][2]int{{35, 60}, {40, 41}, {100, 200}} {
		file := slices.Concat(flactest.FixedInfo(size, 0), made.Part(0, repeat[1]), made.From(repeat[0]))

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64((frames+1)*size), length, "frames repeated from %d to %d", repeat[0], repeat[1])
	}
}

// TestReach checks where the decoder comes to for a sample, and that it reads only the headers of the frames before it.
// The decoder then takes those frames for bytes that it passed over.
func TestReach(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(136, 2, 40, size)

	decoder, err := Open(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 30*size))

	own, start := decoder.position.Last, decoder.current
	require.Equal(t, int64(30), own.Number)

	var found bool

	for sample, want := range map[int64]bool{30 * size: true, 30*size + 1: true, 31*size - 1: true, 40 * size: false} {
		require.NoError(t, decoder.Seek(t.Context(), 0))

		found, err = decoder.reach(t.Context(), sample)
		require.NoError(t, err)
		assert.Equal(t, want, found, "sample %d", sample)

		if want {
			assert.Equal(t, own, decoder.position.Last)
			assert.True(t, decoder.resynced)
		}
	}

	require.NoError(t, decoder.Seek(t.Context(), 0))

	decoder.position.Limit.Offset = start
	found, err = decoder.reach(t.Context(), 30*size)
	require.NoError(t, err)
	assert.False(t, found, "a frame after the limit")

	// A header alone can have any number.
	copy(made.Frames[3], made.Frames[35][:own.Size])

	decoder, err = Open(t.Context(), bytes.NewReader(made.From(0)))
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

	made, info := flactest.FixedRecording(145, 2, 25, 80), flactest.Embedded(flactest.FixedInfo(80, 7), make([]byte, 50))
	file := append(slices.Clone(info), made.From(0)...)

	decoder := &Decoder{source: *newSource(&flactest.HiccupFile{Reader: bytes.NewReader(file), Left: 2, Size: 20})}
	decoder.source.markers = 0

	_, err := decoder.nextHeader(t.Context(), timeline.Unknown)
	require.ErrorIs(t, err, errMarker)
	assert.Equal(t, 20, decoder.source.buffer.Len(), "a decoder without a start reads no further")

	blocks, err := metadata.Read(bytes.NewReader(file))
	require.NoError(t, err)

	decoder.streamInfo.Channels = 1

	_, err = decoder.nextHeader(t.Context(), timeline.Unknown)
	require.ErrorIs(t, err, flactest.ErrBroken)

	_, err = decoder.nextHeader(t.Context(), timeline.Unknown)
	require.ErrorIs(t, err, errMarker)

	decoder.streamInfo = blocks.StreamInfo

	_, err = decoder.nextHeader(t.Context(), timeline.Unknown)
	require.NoError(t, err)

	file = slices.Concat(info, made.Part(0, 10), info, made.Part(10, 20), flactest.FixedInfo(80, 8), made.From(20))

	decoder, err = Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	decoder.source.markers = 0

	for range 19 {
		require.NoError(t, decoder.nextFrame(t.Context(), timeline.Unknown))
		require.NoError(t, decoder.end)
	}

	require.NoError(t, decoder.nextFrame(t.Context(), timeline.Unknown))
	require.ErrorIs(t, decoder.end, errMarker, "a marker after a whole frame counts again")

	decoder.source.afterMarker = true
	decoder.moveTo(decoder.position.Start)
	assert.False(t, decoder.source.afterMarker, "after a move")
}

// TestLenNativeThenOgg checks that an Ogg file right after a native stream starts another stream. The first whole frame
// has a higher number than those of the native one, so only the marker in the first page shows that.
func TestLenNativeThenOgg(t *testing.T) {
	t.Parallel()

	native := flactest.FixedRecording(194, 2, 3, 100)
	pages := flactest.OggStream{Segments: 32, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), flactest.FixedRecording(195, 2, 60, 80).Frames...)
	clear(pages[1][184:2041])

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(flactest.FixedInfo(100, 0), native.From(0), slices.Concat(pages...))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(3*100), length)
}

// TestLenLateMarker checks that a marker so close to the end of the file that no STREAMINFO fits after it does not hide
// the last frame. The foreign frames make Open read every header.
func TestLenLateMarker(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 4

	made, foreign := flactest.FixedRecording(183, 2, frames, size), flactest.FixedRecording(185, 2, frames, size)
	marker := flactest.FixedInfo(size, 0)[:8]

	require.Less(t, len(marker)+len(made.Frames[frames-1]), startSize)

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
		audio := slices.Concat(made.Frames[:300], foreign.Frames[300:303], made.Frames[test.from:test.whole], [][]byte{marker, made.Frames[frames-1]})
		file := append(flactest.FixedInfo(size, test.total*size), slices.Concat(audio...)...)

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, name)
	}
}

// TestReadIntoNext checks that Read goes on into the next stream after a seek has read every header of the first one. A
// marker then stops no search.
func TestReadIntoNext(t *testing.T) {
	t.Parallel()

	made, audio := strays{frames: 1200, at: 300, long: 4, from: 20, block: partBlock}.parts()
	next := append(flactest.FixedInfo(100, 0), flactest.FixedRecording(222, 2, 50, 100).From(0)...)
	file := slices.Concat(flactest.FixedInfo(partBlock, 1200*partBlock), slices.Concat(audio...), next)

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	requireAt(t, decoder, made, 350*partBlock, "past the foreign frames")
	require.NotEmpty(t, decoder.parts)

	assert.Equal(t, io.EOF, play(t, decoder).end)
	assert.Equal(t, int64(50*100), decoder.Position())
}

// TestBeginsGap checks that the search for another stream does not go over a gap in the first one. The first stream has
// none of the whole frames after the number 0 before that gap.
func TestBeginsGap(t *testing.T) {
	t.Parallel()

	const size, gap = 80, 1 << 20

	made := flactest.FixedRecording(225, 2, 30, size).Frames

	again := slices.Clone(made[:12])
	for at := range maxCompared {
		again[1+at] = flactest.Damaged(again[1+at])
	}

	file := slices.Concat(flactest.FixedInfo(size, 0), slices.Concat(made[1:9]...), make([]byte, gap), slices.Concat(made[9:]...),
		slices.Concat(again...))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// Open has found the length, and the frames after it do not count anymore.
	decoder.position.Limit = timeline.Place{Offset: int64(len(file)), Sample: timeline.Unknown}

	found, err := decoder.stretches(t.Context())
	require.NoError(t, err)
	require.Len(t, found.stretches, 2)

	before := decoder.source.work.done

	begins, err := decoder.begins(t.Context(), &found.stretches[0], found.stretches[1].first)
	require.NoError(t, err)
	assert.False(t, begins)
	assert.Less(t, decoder.source.work.done-before, int64(walkSize))
}

// TestReadIntoCrowded checks that the samples of the next stream count from 0 when the first one repeats a frame too often
// for Open to find where the next one starts. That one has larger blocks.
func TestReadIntoCrowded(t *testing.T) {
	t.Parallel()

	const size, frames = 80, 700

	made := flactest.FixedRecording(226, 2, 300, size).Frames
	next := flactest.FixedRecording(227, 2, frames, size+20).Frames
	audio := slices.Concat(made, slices.Repeat(made[5:6], maxStretches), next)

	decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	assert.Equal(t, io.EOF, play(t, decoder).end)
	assert.Equal(t, int64(frames*(size+20)), decoder.Position())
}

// TestReadRepeatInPages checks that an Ogg stream that starts again is still one that ends before the length in
// STREAMINFO. Its pages do not hide another stream.
func TestReadRepeatInPages(t *testing.T) {
	t.Parallel()

	const size = 80

	// A frame of another stream in the pages does not start one, since its number is not 0.
	audio := slices.Insert(flactest.FixedRecording(228, 2, 100, size).Frames, 50, flactest.FixedRecording(229, 2, 11, size).Frames[10])
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, 150*size), audio...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[:6]...), slices.Concat(pages[1:]...))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(100*size), length)
	assert.Equal(t, io.ErrUnexpectedEOF, play(t, decoder).end)
}

// TestReadIntoHidden checks that the samples of the next Ogg stream count from 0 although damage hides its start. No page
// of the first stream is whole, so those of the next one look like more of it.
func TestReadIntoHidden(t *testing.T) {
	t.Parallel()

	const frames, size = 12, 100

	pages := flactest.OggStream{Segments: 32, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(40, 0), flactest.FixedRecording(223, 2, frames, 40).Frames...)
	next := flactest.OggStream{Segments: 32, Serial: flactest.FLACSerial + 1}.Pages(flactest.FixedInfo(size, 0), flactest.FixedRecording(224, 2, frames, size).Frames...)

	for _, page := range slices.Concat(pages, next[:1]) {
		// Only the checksum is wrong.
		page[22] ^= 1
	}

	for _, decoder := range openBoth(t, slices.Concat(slices.Concat(pages...), slices.Concat(next...))) {
		assert.Equal(t, io.EOF, play(t, decoder).end)
		assert.Equal(t, int64(frames*size), decoder.Position())
	}
}

// TestJoinedAgain checks an Ogg file whose first pages come again. The audio tells whether that is the same stream,
// which then goes on to its end, or another one with the same number.
func TestJoinedAgain(t *testing.T) {
	t.Parallel()

	const size, count = 80, 200

	stream, other := flactest.FixedRecording(221, 2, count, size), flactest.FixedRecording(222, 2, 2*count, size)

	for name, total := range map[string]uint64{"right": count, "unknown": 0, "too low": count / 2, "too high": 2 * count} {
		head := flactest.FixedInfo(size, total*size)
		pages := flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(head, stream.Frames...)
		later := flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(head, other.Frames...)

		for _, file := range [][][]byte{slices.Concat(pages[:20], pages), slices.Concat(pages, later)} {
			decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(file...)))
			require.NoError(t, err)

			length, _ := decoder.Len()
			assert.Equal(t, int64(count*size), length, name)
			require.NoError(t, decoder.Seek(t.Context(), length/2), name)

			got := play(t, decoder).samples
			assert.True(t, slices.Equal(stream.Samples[count*size:], got[:count*size]), name)
		}
	}
}
