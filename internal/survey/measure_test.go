// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// TestLen checks that the frames give the length, whatever STREAMINFO says and whatever follows them.
func TestLen(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(24, 2, 50, 80)
	audio := made.From(0)

	for name, file := range map[string][]byte{
		"right total":     append(flactest.FixedInfo(80, 50*80), audio...),
		"no total":        append(flactest.FixedInfo(80, 0), audio...),
		"total too small": append(flactest.FixedInfo(80, 100), audio...),
		"no metadata":     audio,
		"tag at the end":  slices.Concat(flactest.FixedInfo(80, 50*80), audio, make([]byte, 3*timeline.Reach(0))),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length := walker.Position.Limit.Sample
			assert.Equal(t, int64(50*80), length)
			assert.Zero(t, walker.Index())
			assert.Equal(t, walk.Stats{Frames: 1, Resyncs: 0, Silenced: 0}, walker.Stats)

			got, err := flactest.ReadAll(walker.Read, 1000)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, made.Samples, got)
			assert.Equal(t, length, walker.Index())
		})
	}
}

// TestLenDamagedHeader checks that a damaged header in another stream does not hide what the numbers there
// count, whichever of its first frames it belongs to.
func TestLenDamagedHeader(t *testing.T) {
	t.Parallel()

	const (
		frames  = 300
		size    = 320
		damages = 40
	)

	first, second := flactest.FixedRecording(124, 2, frames, size), flactest.VariableRecording(false)

	for at := 1; at <= damages; at++ {
		whole := second.Frames[at]

		second.Frames[at] = make([]byte, len(whole))

		walker, err := openFile(t.Context(), bytes.NewReader(append(first.From(0), second.From(0)...)))
		require.NoError(t, err)

		assert.Equal(t, int64(frames*size), walker.Position.Limit.Sample, "header of frame %d", at)

		second.Frames[at] = whole
	}
}

// TestLenMarker checks that a marker ends the length when damage has destroyed the first frames after it. The numbers
// that are left can go down or on, and nothing else shows the other stream.
func TestLenMarker(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(127, 2, 600, size)

	for name, test := range map[string]struct {
		first *flactest.Recording
		other *flactest.Recording
		lost  int
	}{
		"numbers that go down":     {made, flactest.FixedRecording(128, 2, 400, size), 1},
		"numbers that go on":       {flactest.FixedRecording(127, 2, 3, size), flactest.FixedRecording(129, 2, 400, size), 9},
		"after a single frame":     {flactest.FixedRecording(127, 2, 1, size), flactest.FixedRecording(130, 2, 400, size), 0},
		"no frame after it":        {made, flactest.FixedRecording(131, 2, 1, size), 1},
		"blocks of another length": {made, flactest.FixedRecording(132, 2, 900, 3*size), 2},
	} {
		lost := test.other.Part(0, test.lost)
		file := slices.Concat(flactest.FixedInfo(size, 0), test.first.From(0), flactest.FixedInfo(size, 900*size), make([]byte, len(lost)), test.other.From(test.lost))

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		// The marker ends only the length. Read plays on into the other stream.
		got := play(walker)
		assert.Equal(t, int64(len(test.first.Samples)/2), got.length, name)
		assert.Equal(t, test.first.Samples, got.samples[:len(test.first.Samples)], name)
		assert.Equal(t, int64(len(test.first.Frames)+len(test.other.Frames)-test.lost), got.stats.Frames, name)
	}
}

// TestLenEarlyMarker checks that a marker in a tag before the stream does not end the length. A search in the first
// frames starts before the tag when no frame comes right after the metadata.
func TestLenEarlyMarker(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(133, 2, 500, 80), flactest.FixedRecording(149, 2, 400, 80)
	tag := append(flactest.ID3v2{Body: 42, Footer: false}.Bytes()[:10], flactest.FixedInfo(80, 1)...)
	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(tag, flactest.FixedInfo(80, 0), make([]byte, 100), made.From(0), other.From(1))))
	require.NoError(t, err)

	assert.Equal(t, int64(500*80), walker.Position.Limit.Sample)
}

// TestLenCopy checks that a marker with the STREAMINFO of the stream itself ends no length. It comes again where a
// download has started again, and inside some streams.
func TestLenCopy(t *testing.T) {
	t.Parallel()

	const size = 80

	for _, frames := range []int{20, 600} {
		first, other := flactest.FixedRecording(143, 2, frames, size), flactest.FixedRecording(144, 2, frames, size)
		half, whole := int64(frames/2*size), int64(frames*size)
		part := first.Part(0, frames/2)
		cut := append(slices.Clone(part[:len(part)-50]), make([]byte, 50)...)

		for name, test := range map[string]struct {
			first []byte
			then  []byte
			// lengths holds the lengths without a total in STREAMINFO and with one.
			lengths [2]int64
		}{
			"the whole stream":         {part, first.From(0), [2]int64{whole, whole}},
			"the rest":                 {part, first.From(frames / 2), [2]int64{whole, whole}},
			"the rest after damage":    {cut, first.From(frames / 2), [2]int64{whole, whole}},
			"the rest after a gap":     {part, first.From(frames/2 + 3), [2]int64{whole, whole}},
			"the stream twice":         {first.From(0), first.From(0), [2]int64{whole, whole}},
			"another one of that size": {part, other.From(0), [2]int64{half, half}},
		} {
			for at, total := range []uint64{0, uint64(whole)} {
				info := flactest.FixedInfo(size, total)

				// Small reads can end inside the copy.
				file := bytes.NewReader(slices.Concat(info, test.first, info, test.then))

				walker, err := openFile(t.Context(), &flactest.HiccupFile{Reader: file, Left: 0, Size: 50})
				require.NoError(t, err, name)

				assert.Equal(t, test.lengths[at], walker.Position.Limit.Sample, "%s, %d frames, total %d", name, frames, total)
			}
		}
	}
}

// TestLenDoubtfulMarker checks that no marker ends the length when STREAMINFO gives the length of the whole file, or when
// the stream has no STREAMINFO to tell a copy by.
func TestLenDoubtfulMarker(t *testing.T) {
	t.Parallel()

	const frames = 600

	made, info := flactest.FixedRecording(148, 2, frames, 80), flactest.FixedInfo(80, frames*80)
	start, rest := made.Part(0, 20), made.From(20)

	damaged := slices.Clone(info)
	damaged[30] ^= 1

	for name, file := range map[string][]byte{
		"a damaged copy":            slices.Concat(info, start, damaged, rest),
		"joined midway":             slices.Concat(start[len(made.Frames[0]):], info, rest),
		"joined midway, and a loss": slices.Concat(start[len(made.Frames[0]):], info, made.From(23), made.Part(100, 200)),
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		assert.Equal(t, int64(frames*80), walker.Position.Limit.Sample, name)
	}
}

// TestLenSingleFrame checks that Read goes on after a marker as it does in a stream that cannot seek, when only one
// frame comes before it. The length still leaves out the frames after it.
func TestLenSingleFrame(t *testing.T) {
	t.Parallel()

	first, other := flactest.FixedRecording(141, 2, 1, 160), flactest.FixedRecording(142, 2, 20, 16)

	walkers := openBoth(t, slices.Concat(flactest.VariableInfo(44100, 2, 16), first.From(0), flactest.FixedInfo(16, 0), other.From(1)))
	streamed, file := play(walkers[0]), play(walkers[1])

	assert.Equal(t, int64(160), file.length)
	assert.Equal(t, walkers[0].Index(), walkers[1].Index())

	streamed.length = file.length
	assert.Equal(t, streamed, file)
}

// TestLenOddBlocks checks that a stream is not cut short when its block size changes although its numbers
// count frames. The index of a sample then seems to go down where the numbers go on. That is no end of the stream, even
// if STREAMINFO says so.
func TestLenOddBlocks(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(120, 2, 300, 80)
	for number := range uint64(500) {
		part := flactest.Noise(number, 2, 20, 16)
		made.Add(part, part.Header(300+number))
	}

	for _, total := range []uint64{0, 300*80 + 20} {
		walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, total), made.From(0)...)))
		require.NoError(t, err)

		assert.Equal(t, int64(799*80+20), walker.Position.Limit.Sample, "total %d", total)
	}
}

// TestLenCanceled checks that Measure gives the error of a context that ends during any step of the search for
// the end of a stream.
func TestLenCanceled(t *testing.T) {
	t.Parallel()

	file := append(flactest.FixedRecording(121, 2, 100, 500).From(0), flactest.FixedRecording(122, 2, 30, 300).From(0)...)

	for checks := 0; ; checks++ {
		_, err := openFile(&endingContext{Context: t.Context(), checks: checks}, bytes.NewReader(file))
		if err == nil {
			assert.Greater(t, checks, 20)

			break
		}

		require.ErrorIs(t, err, context.Canceled)
	}
}

// TestMeasureFailure checks that Measure gives the error of a file, whichever read or seek fails first. A second
// stream in the file takes more of them.
func TestMeasureFailure(t *testing.T) {
	t.Parallel()

	head, first, second := flactest.FixedInfo(500, 0), flactest.FixedRecording(35, 2, 100, 500), flactest.FixedRecording(36, 2, 30, 300)

	for name, data := range map[string][]byte{
		"native": slices.Concat(head, first.From(0), second.From(0)),
		"ogg": slices.Concat(append(
			flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(head, first.Frames...),
			flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(head, second.Frames...)...,
		)...),
	} {
		reads, seeks, err := flactest.Failures(data, func(file io.ReadSeeker) error {
			walker, err := openFile(t.Context(), file)
			assert.Equal(t, err == nil, walker != nil, name)

			return err
		})
		require.NoError(t, err, name)
		assert.Greater(t, reads, 10, name)
		assert.Greater(t, seeks, 10, name)
	}
}

// TestMeasureLoneFrame checks a stream with a single frame that is not its first one. The frames of the stream after
// it do not change what the number of that frame counts, so a seek to the start gives what Read gave after Measure.
func TestMeasureLoneFrame(t *testing.T) {
	t.Parallel()

	head, made := flactest.VariableInfo(44100, 2, 16), flactest.FixedRecording(219, 2, 8, 20)
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames[1])
	next := flactest.OggStream{Segments: 2, Serial: flactest.LaterSerial}.Pages(head, made.Frames[2:]...)

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(append(pages, next...)...)))
	require.NoError(t, err)

	assert.Equal(t, int64(21), walker.Position.Limit.Sample, "the number counts samples")

	want, end := flactest.ReadAll(walker.Read, 100)
	require.NoError(t, Find(t.Context(), walker, 0))

	got, again := flactest.ReadAll(walker.Read, 100)
	assert.Equal(t, want, got)
	assert.Equal(t, end, again)
	assert.Len(t, got, 2*7*20)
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
		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length := walker.Position.Limit.Sample
		want := play(walker)
		end := walker.Index()

		for _, sample := range []int64{0, length / 2, length} {
			require.NoError(t, Find(t.Context(), walker, sample))

			got := play(walker)
			assert.Equal(t, want.end, got.end, "%s, after a seek to %d", name, sample)
			assert.True(t, slices.Equal(want.samples[2*sample:], got.samples), "%s, after a seek to %d", name, sample)
			assert.Equal(t, end, walker.Index(), "%s, after a seek to %d", name, sample)
		}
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

		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		require.Equal(t, int64(40*size), walker.Position.Limit.Sample, name)

		stream, err := openStream(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		want, got := play(stream), play(walker)
		assert.Equal(t, int64(2*size+size/2), got.stats.Silenced, name)
		assert.True(t, slices.Equal(want.samples, got.samples), name)
	}
}

// TestLenSplice checks that a stream that a server sends from the middle does not lack the samples before that. The
// length is then that of the first stream, although another one after it reaches the length in STREAMINFO.
func TestLenSplice(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(67, 2, 130, 80), flactest.FixedRecording(68, 2, 160, 80)

	// Each case has the frame that the stream starts with.
	for name, first := range map[string]int{"near the start": 9, "far from it": 70} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			table := flactest.SeekTable(flactest.SeekPoint{Sample: uint64(first * 80), Offset: 0, BlockSize: 80})

			file := slices.Concat(flactest.FixedInfo(80, 160*80, table), made.From(first), other.From(0))

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)
			assert.Equal(t, int64(130*80), walker.Position.Limit.Sample)
		})
	}
}
