// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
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

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, known := decoder.Len()
			assert.True(t, known)
			assert.Equal(t, int64(50*80), length)
			assert.Zero(t, decoder.Position())
			assert.Equal(t, Stats{Frames: 1, Resyncs: 0, Silenced: 0}, decoder.Stats())

			got, err := readAll(t, decoder, 1000)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, made.Samples, got)
			assert.Equal(t, length, decoder.Position())
		})
	}

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, 50*80), audio...)))
	require.NoError(t, err)

	length, known := decoder.Len()
	assert.False(t, known)
	assert.Zero(t, length)
}

// TestLenFormatChange checks that the length and the audio end where the format changes, whatever follows.
func TestLenFormatChange(t *testing.T) {
	t.Parallel()

	const size = 80

	first := flactest.FixedRecording(25, 2, 600, size)

	for name, others := range map[string][]byte{
		"to one with more frames":        flactest.FixedRecording(26, 1, 900, size).From(0),
		"to one with fewer frames":       flactest.FixedRecording(27, 3, 300, size).From(0),
		"twice":                          append(flactest.FixedRecording(28, 1, 700, size).From(0), flactest.FixedRecording(29, 3, 300, size).From(0)...),
		"and comes back":                 append(flactest.FixedRecording(30, 1, 900, size).From(0), flactest.FixedRecording(31, 2, 500, size).From(0)...),
		"and comes back with more of it": append(flactest.FixedRecording(32, 1, 50, size).From(0), flactest.FixedRecording(33, 2, 900, size).From(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := Open(t.Context(), bytes.NewReader(append(first.From(0), others...)))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(600*size), length)

			for _, sample := range []int64{0, length - 1} {
				require.NoError(t, decoder.Seek(t.Context(), sample))

				got, err := readAll(t, decoder, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, first.Samples[2*sample:], got)
			}
		})
	}
}

// TestLenOtherStream checks that the length and seeks are those of the stream that a file starts with, and
// that Read plays on into the ones after it.
func TestLenOtherStream(t *testing.T) {
	t.Parallel()

	const size = 80

	first := flactest.FixedRecording(100, 2, 600, size)

	short := flactest.FixedRecording(101, 2, 600, size)
	end := flactest.Noise(102, 2, size/2, 16)
	short.Add(end, end.Header(600))

	cut := flactest.FixedRecording(103, 2, 600, size)
	cut.Frames[599] = flactest.Damaged(cut.Frames[599])
	clear(cut.Samples[2*599*size:])

	for name, streams := range map[string][]*flactest.Recording{
		"of the same length":            {first, flactest.FixedRecording(105, 2, 600, size)},
		"that is shorter":               {first, flactest.FixedRecording(106, 2, 90, size)},
		"that is longer":                {first, flactest.FixedRecording(107, 2, 2000, size)},
		"with longer blocks":            {first, flactest.FixedRecording(108, 2, 200, 4*size)},
		"with shorter blocks":           {first, flactest.FixedRecording(109, 2, 1500, size/4)},
		"of a single frame":             {first, flactest.FixedRecording(110, 2, 1, size)},
		"after a few frames":            {flactest.FixedRecording(111, 2, 3, size), flactest.FixedRecording(112, 2, 600, 3*size)},
		"after a shorter last frame":    {short, flactest.FixedRecording(113, 2, 600, 2*size)},
		"after a damaged last frame":    {cut, flactest.FixedRecording(114, 2, 600, size)},
		"with sample numbers":           {first, flactest.VariableRecording(true)},
		"with unmarked sample numbers":  {first, flactest.VariableRecording(false)},
		"after unmarked sample numbers": {flactest.VariableRecording(false), first},
		"twice":                         {first, flactest.FixedRecording(115, 2, 300, size), flactest.FixedRecording(116, 2, 900, 2*size)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, want := streams[0].From(0), slices.Clone(streams[0].Samples)

			for _, stream := range streams[1:] {
				file, want = append(file, stream.From(0)...), append(want, stream.Samples...)
			}

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(len(streams[0].Samples)/2), length)

			got := make([]int32, 2*size)

			for sample := int64(0); sample < length-size; sample += 1 + length/70 {
				require.NoError(t, decoder.Seek(t.Context(), sample))

				_, err = decoder.Read(got)
				require.NoError(t, err)
				require.Equal(t, want[2*sample:2*(sample+size)], got, "sample %d", sample)
			}

			for _, sample := range []int64{length - size/4, length, 0} {
				require.NoError(t, decoder.Seek(t.Context(), sample))
				assert.Equal(t, sample, decoder.Position())

				got, err := readAll(t, decoder, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, want[2*sample:], got)
			}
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

		decoder, err := Open(t.Context(), bytes.NewReader(append(first.From(0), second.From(0)...)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, "header of frame %d", at)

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

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		// The marker ends only the length. Read plays on into the other stream.
		got := play(t, decoder)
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
	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(tag, flactest.FixedInfo(80, 0), make([]byte, 100), made.From(0), other.From(1))))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(500*80), length)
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

				decoder, err := Open(t.Context(), &flactest.HiccupFile{Reader: file, Left: 0, Size: 50})
				require.NoError(t, err, name)

				length, _ := decoder.Len()
				assert.Equal(t, test.lengths[at], length, "%s, %d frames, total %d", name, frames, total)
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
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*80), length, name)
	}
}

// TestLenSingleFrame checks that Read goes on after a marker as it does in a stream that cannot seek, when only one
// frame comes before it. The length still leaves out the frames after it.
func TestLenSingleFrame(t *testing.T) {
	t.Parallel()

	first, other := flactest.FixedRecording(141, 2, 1, 160), flactest.FixedRecording(142, 2, 20, 16)

	decoders := openBoth(t, slices.Concat(flactest.VariableInfo(44100, 2, 16), first.From(0), flactest.FixedInfo(16, 0), other.From(1)))
	streamed, file := play(t, decoders[0]), play(t, decoders[1])

	assert.Equal(t, int64(160), file.length)
	assert.Equal(t, decoders[0].Position(), decoders[1].Position())

	streamed.length = file.length
	assert.Equal(t, streamed, file)
}

// TestRecount checks that only the next eight headers after a frame can show what its number counts, and that they stay
// unused.
func TestRecount(t *testing.T) {
	t.Parallel()

	const size = 16

	made := &flactest.Recording{Frames: nil, Samples: nil}
	for _, number := range []uint64{0, 100, 200, 300, 400, 500, 600, 700, 800, 900, 901} {
		part := flactest.Noise(number, 1, size, 16)
		made.Add(part, part.Header(number))
	}

	decoder, err := Open(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)

	// The numbers count samples until two in a row show that they count frames.
	for at, want := range map[int]int64{1: 100, 2: 200 * size, 9: 900 * size, 10: 901} {
		decoder.position.Found = 1
		decoder.moveTo(timeline.Place{Offset: int64(at * len(made.Frames[0])), Sample: timeline.Unknown})
		require.NoError(t, decoder.nextFrame(t.Context(), source.NoLimit))

		found, err := decoder.recount(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, found.Sample, "frame %d", at)
		assert.Equal(t, decoder.current+decoder.size, decoder.source.Place().Offset, "frame %d", at)
	}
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
		decoder, err := Open(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, total), made.From(0)...)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64(799*80+20), length, "total %d", total)
	}
}

// TestLenCanceled checks that Open gives the error of a context that ends during any step of the search for
// the end of a stream.
func TestLenCanceled(t *testing.T) {
	t.Parallel()

	file := append(flactest.FixedRecording(121, 2, 100, 500).From(0), flactest.FixedRecording(122, 2, 30, 300).From(0)...)

	for checks := 0; ; checks++ {
		_, err := Open(&endingContext{Context: t.Context(), checks: checks}, bytes.NewReader(file))
		if err == nil {
			assert.Greater(t, checks, 20)

			break
		}

		require.ErrorIs(t, err, context.Canceled)
	}
}
