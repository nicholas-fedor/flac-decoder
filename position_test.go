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
)

// TestJoinedBelow31Bits checks the positions in an old stream that is joined at a number that could count
// frames, right before one that is too large for that.
func TestJoinedBelow31Bits(t *testing.T) {
	t.Parallel()

	const (
		start  = 1<<31 - 100
		frames = 40
		size   = 500
	)

	made := &flactest.Recording{Frames: nil, Samples: nil}

	for at := range uint64(frames) {
		part := flactest.Noise(at, 2, size, 16)
		made.Add(part, part.Header(start+at*size))
	}

	decoder, err := Open(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)
	assert.Equal(t, int64(start), decoder.Position())

	length, _ := decoder.Len()
	assert.Equal(t, int64(start+frames*size), length)

	got := make([]int32, 2)

	for sample := int64(0); sample < frames*size; sample += 333 {
		require.NoError(t, decoder.Seek(t.Context(), start+sample))
		require.Equal(t, start+sample, decoder.Position())

		_, err = decoder.Read(got)
		require.NoError(t, err)
		require.Equal(t, made.Samples[2*sample:2*sample+2], got, "sample %d", sample)
	}
}

// TestReadRepeatOther checks that damaged frames in a second and a third stream give as many silent samples as in a
// stream that cannot seek. The second one holds a repeat, and the third one lacks its first frame.
func TestReadRepeatOther(t *testing.T) {
	t.Parallel()

	const size = 80

	first := flactest.FixedRecording(190, 2, 40, size)
	second, third := flactest.FixedRecording(191, 2, 40, 2*size).Frames, flactest.FixedRecording(192, 2, 40, size/2).Frames
	lost := make([]byte, 100)

	for name, start := range map[string][]byte{"marked": flactest.FixedInfo(2*size, 0), "unmarked": nil} {
		file := slices.Concat(flactest.FixedInfo(size, 0), first.From(0), start,
			slices.Concat(second[:10]...), slices.Concat(second[5:8]...), lost, slices.Concat(second[9:12]...),
			slices.Concat(third[1:8]...), lost, slices.Concat(third[9:]...))

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		require.Equal(t, int64(40*size), length, name)

		stream, err := OpenStream(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		want, got := play(t, stream), play(t, decoder)
		assert.Equal(t, int64(2*size+size/2), got.stats.Silenced, name)
		assert.True(t, slices.Equal(want.samples, got.samples), name)
	}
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

	for _, decoder := range openBoth(t, slices.Concat(pages...)) {
		assert.Equal(t, int64(40), play(t, decoder).stats.Silenced)
	}
}

// TestReadCutRepeat checks that a stream that repeats some of its frames still shows that it was cut before the length
// in STREAMINFO.
func TestReadCutRepeat(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(193, 2, 60, size)
	file := slices.Concat(flactest.FixedInfo(size, 100*size), made.Part(0, 30), made.From(20))

	decoder, err := Open(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(60*size), length)
	assert.Equal(t, io.ErrUnexpectedEOF, play(t, decoder).end)
}

// TestSeekLenOther checks that a seek to the damaged end of a stream leaves the numbers of the next one to count blocks
// of another size. A damaged frame in it then gives as many silent samples as without the seek.
func TestSeekLenOther(t *testing.T) {
	t.Parallel()

	const frames, size, block = 100, 80, 160

	first, second := flactest.FixedRecording(165, 2, frames, size), flactest.FixedRecording(166, 2, frames, block)

	first.Frames[frames-1], second.Frames[30] = flactest.Damaged(first.Frames[frames-1]), flactest.Damaged(second.Frames[30])

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(flactest.FixedInfo(size, 0), first.From(0), second.From(0))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	require.Equal(t, int64(frames*size), length)

	for _, left := range []int64{0, 10, size, 2 * size} {
		require.NoError(t, decoder.Seek(t.Context(), length-left))

		got, err := readAll(t, decoder, 1024)
		require.ErrorIs(t, err, io.EOF)
		assert.Len(t, got, int(2*(left+frames*block)), "%d samples before the end", left)
	}
}

// TestSeekReplay checks that a file plays the same again after a seek, although the frames of its second stream have
// shown what numbers count while they played.
func TestSeekReplay(t *testing.T) {
	t.Parallel()

	marked, unmarked := flactest.VariableRecording(true), flactest.VariableRecording(false)
	single, short := flactest.FixedRecording(146, 2, 1, 160), flactest.FixedRecording(147, 2, 20, 16)

	// ogg returns two streams in an Ogg file.
	ogg := func(info []byte, frames [][]byte, others ...[]byte) []byte {
		return slices.Concat(append(
			flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(info, frames...),
			flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(16, 0), others...)...,
		)...)
	}

	for name, file := range map[string][]byte{
		"native":                  slices.Concat(flactest.FixedInfo(80, 0), marked.Part(0, 5), flactest.FixedInfo(80, 900), unmarked.Part(1, 10)),
		"ogg":                     ogg(flactest.FixedInfo(80, 0), marked.Frames[:3], unmarked.Frames[1:10]...),
		"ogg with a single frame": ogg(flactest.VariableInfo(44100, 2, 16), single.Frames, short.Frames[1:]...),
	} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length, _ := decoder.Len()
		want := play(t, decoder)
		end := decoder.Position()

		for _, sample := range []int64{0, length / 2, length} {
			require.NoError(t, decoder.Seek(t.Context(), sample))

			got := play(t, decoder)
			assert.Equal(t, want.end, got.end, "%s, after a seek to %d", name, sample)
			assert.True(t, slices.Equal(want.samples[2*sample:], got.samples), "%s, after a seek to %d", name, sample)
			assert.Equal(t, end, decoder.Position(), "%s, after a seek to %d", name, sample)
		}
	}
}

// TestPositionLate checks a stream that lacks frames after each of its first three. The frames after those are the
// first ones that show that the numbers count frames, although STREAMINFO says otherwise.
func TestPositionLate(t *testing.T) {
	t.Parallel()

	stream := flactest.VariableInfo(44100, 2, 16)
	for _, number := range []uint64{0, 40, 80, 81, 82} {
		stream = append(stream, flactest.Noise(223, 2, 16, 16).Frame(number)...)
	}

	decoder, err := Open(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(83*16), length)
}
