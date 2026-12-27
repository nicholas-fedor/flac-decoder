// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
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

				walker, failed := requireReadErrors(t, file, 400)
				assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample)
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

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		assert.Equal(t, int64((frames+1)*size), walker.Position.Limit.Sample, "frames repeated from %d to %d", repeat[0], repeat[1])
	}
}

// TestLenNativeThenOgg checks that an Ogg file right after a native stream starts another stream. The first whole frame
// has a higher number than those of the native one, so only the marker in the first page shows that.
func TestLenNativeThenOgg(t *testing.T) {
	t.Parallel()

	native := flactest.FixedRecording(194, 2, 3, 100)
	pages := flactest.OggStream{Segments: 32, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), flactest.FixedRecording(195, 2, 60, 80).Frames...)
	clear(pages[1][184:2041])

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(flactest.FixedInfo(100, 0), native.From(0), slices.Concat(pages...))))
	require.NoError(t, err)

	assert.Equal(t, int64(3*100), walker.Position.Limit.Sample)
}

// TestLenLateMarker checks that a marker so close to the end of the file that no STREAMINFO fits after it does not hide
// the last frame. The foreign frames make Measure read every header.
func TestLenLateMarker(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 4

	made, foreign := flactest.FixedRecording(183, 2, frames, size), flactest.FixedRecording(185, 2, frames, size)
	marker := flactest.FixedInfo(size, 0)[:8]

	require.Less(t, len(marker)+len(made.Frames[frames-1]), len(flactest.FixedInfo(size, 0)))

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

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample, name)
	}
}

// TestReadIntoNext checks that Read goes on into the next stream after a seek has read every header of the first one. A
// marker then stops no search.
func TestReadIntoNext(t *testing.T) {
	t.Parallel()

	made, audio := strays{frames: 1200, at: 300, long: 4, from: 20, block: partBlock}.parts()
	next := append(flactest.FixedInfo(100, 0), flactest.FixedRecording(222, 2, 50, 100).From(0)...)
	file := slices.Concat(flactest.FixedInfo(partBlock, 1200*partBlock), slices.Concat(audio...), next)

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	requireAt(t, walker, made, 350*partBlock, "past the foreign frames")
	require.NotEmpty(t, walker.Parts)

	assert.Equal(t, io.EOF, play(walker).end)
	assert.Equal(t, int64(50*100), walker.Index())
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

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// Measure has found the length, and the frames after it do not count anymore.
	walker.Position.Limit = timeline.Place{Offset: int64(len(file)), Sample: timeline.Unknown}

	found, err := explorer{walk: walker}.stretches(t.Context())
	require.NoError(t, err)
	require.Len(t, found.stretches, 2)

	before := walker.Source.Work.Done

	begins, err := explorer{walk: walker}.begins(t.Context(), &found.stretches[0], found.stretches[1].first)
	require.NoError(t, err)
	assert.False(t, begins)
	assert.Less(t, walker.Source.Work.Done-before, int64(walkSize))
}

// TestReadIntoCrowded checks that the samples of the next stream count from 0 when the first one repeats a frame too often
// for Measure to find where the next one starts. That one has larger blocks.
func TestReadIntoCrowded(t *testing.T) {
	t.Parallel()

	const size, frames = 80, 700

	made := flactest.FixedRecording(226, 2, 300, size).Frames
	next := flactest.FixedRecording(227, 2, frames, size+20).Frames
	audio := slices.Concat(made, slices.Repeat(made[5:6], maxStretches), next)

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, 0), slices.Concat(audio...)...)))
	require.NoError(t, err)

	assert.Equal(t, io.EOF, play(walker).end)
	assert.Equal(t, int64(frames*(size+20)), walker.Index())
}

// TestReadRepeatInPages checks that an Ogg stream that starts again is still one that ends before the length in
// STREAMINFO. Its pages do not hide another stream.
func TestReadRepeatInPages(t *testing.T) {
	t.Parallel()

	const size = 80

	// A frame of another stream in the pages does not start one, since its number is not 0.
	audio := slices.Insert(flactest.FixedRecording(228, 2, 100, size).Frames, 50, flactest.FixedRecording(229, 2, 11, size).Frames[10])
	pages := flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, 150*size), audio...)

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[:6]...), slices.Concat(pages[1:]...))))
	require.NoError(t, err)

	assert.Equal(t, int64(100*size), walker.Position.Limit.Sample)
	assert.Equal(t, io.ErrUnexpectedEOF, play(walker).end)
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

	for _, walker := range openBoth(t, slices.Concat(slices.Concat(pages...), slices.Concat(next...))) {
		assert.Equal(t, io.EOF, play(walker).end)
		assert.Equal(t, int64(frames*size), walker.Index())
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
			walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(file...)))
			require.NoError(t, err)

			length := walker.Position.Limit.Sample
			assert.Equal(t, int64(count*size), length, name)
			require.NoError(t, Find(t.Context(), walker, length/2), name)

			got := play(walker).samples
			assert.True(t, slices.Equal(stream.Samples[count*size:], got[:count*size]), name)
		}
	}
}

// TestOggStreams checks files with more than one stream. The FLAC stream is found among the others. When another
// one follows, the length and the seeks are those of the first one, and Read plays on. Either one can be a native one.
func TestOggStreams(t *testing.T) {
	t.Parallel()

	const size = 80

	first, later := flactest.FixedRecording(202, 2, 40, size), flactest.FixedRecording(203, 2, 30, size)
	head := flactest.FixedInfo(size, 0)
	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, first.Frames...)
	next := flactest.OggStream{Segments: 3, Serial: flactest.LaterSerial}.Pages(head, later.Frames...)
	other := [][]byte{flactest.OggDecoy(flactest.OggFirst), flactest.OggDecoy(0), flactest.OggDecoy(0)}
	native := func(made *flactest.Recording) [][]byte { return [][]byte{head, made.From(0)} }

	mixed := append(make([][]byte, 0, 2*len(pages)), other[0], pages[0])
	for _, page := range pages[1:] {
		mixed = append(mixed, page, other[1])
	}

	both := slices.Concat(first.Samples, later.Samples)

	for name, tt := range map[string]struct {
		pages [][]byte
		want  []int32
	}{
		"side by side":             {mixed, first.Samples},
		"after a tag":              {append([][]byte{flactest.ID3v2{Body: 50, Footer: false}.Bytes()}, pages...), first.Samples},
		"after another stream":     {slices.Concat(other, pages), first.Samples},
		"before another stream":    {slices.Concat(pages, other), first.Samples},
		"one after the other":      {slices.Concat(pages, next), both},
		"mixed, then one after it": {slices.Concat(mixed, next), both},
		"with another in between":  {slices.Concat(pages, other, next), both},
		"after a native one":       {slices.Concat(native(first), next), both},
		"before a native one":      {slices.Concat(pages, native(later)), both},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(tt.pages...)
			length := int64(len(first.Samples) / 2)

			walkers := openBoth(t, file)
			for _, walker := range walkers {
				got := play(walker)
				assert.Equal(t, io.EOF, got.end)
				assert.Equal(t, tt.want, got.samples)
				assert.Zero(t, got.stats.Silenced)
			}

			known := walkers[1].Position.Limit.Sample
			assert.Equal(t, length, known)

			for _, sample := range []int64{length, length - 1, length / 2, 0} {
				require.NoError(t, Find(t.Context(), walkers[1], sample))
				assert.True(t, slices.Equal(tt.want[2*sample:], play(walkers[1]).samples), "after a seek to %d", sample)
			}
		})
	}

	_, err := openFile(t.Context(), bytes.NewReader(append(flactest.OggDecoy(flactest.OggFirst), strings.Repeat("vorbis", 100)...)))
	require.ErrorIs(t, err, walk.ErrNoStream)
}

// TestReadMissedStart checks a second Ogg stream that lacks its first page, between two damaged pages with audio. Its
// first frames then seem to be in the first stream, and the length cannot leave them out. The numbers still count
// blocks of its own size.
func TestReadMissedStart(t *testing.T) {
	t.Parallel()

	first, second := flactest.FixedRecording(196, 2, 4, 80), flactest.FixedRecording(197, 2, 40, 40)
	second.Frames[20] = flactest.Damaged(second.Frames[20])

	pages := slices.Concat(
		flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), first.Frames...),
		flactest.OggStream{Segments: 6, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(40, 0), second.Frames...)[1:],
	)

	// The checksums of both pages do not match then, but their frames are whole.
	pages[1][6]++
	pages[2][6]++

	for _, walker := range openBoth(t, slices.Concat(pages...)) {
		assert.Equal(t, int64(40), play(walker).stats.Silenced)
	}
}
