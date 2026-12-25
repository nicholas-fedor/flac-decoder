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
)

// TestLen checks that the frames give the length, whatever STREAMINFO says and whatever follows them.
func TestLen(t *testing.T) {
	t.Parallel()

	made := fixedStream(24, 2, 50, 80)
	audio := made.from(0)

	for name, file := range map[string][]byte{
		"right total":     append(fixedInfo(80, 50*80), audio...),
		"no total":        append(fixedInfo(80, 0), audio...),
		"total too small": append(fixedInfo(80, 100), audio...),
		"no metadata":     audio,
		"tag at the end":  slices.Concat(fixedInfo(80, 50*80), audio, make([]byte, 3*minLead)),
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
			assert.Equal(t, made.samples, got)
			assert.Equal(t, length, decoder.Position())
		})
	}

	decoder, err := OpenStream(t.Context(), bytes.NewReader(append(fixedInfo(80, 50*80), audio...)))
	require.NoError(t, err)

	length, known := decoder.Len()
	assert.False(t, known)
	assert.Zero(t, length)
}

// TestLenFormatChange checks that the length and the audio end where the format changes, whatever follows.
func TestLenFormatChange(t *testing.T) {
	t.Parallel()

	const size = 80

	first := fixedStream(25, 2, 600, size)

	for name, others := range map[string][]byte{
		"to one with more frames":        fixedStream(26, 1, 900, size).from(0),
		"to one with fewer frames":       fixedStream(27, 3, 300, size).from(0),
		"twice":                          append(fixedStream(28, 1, 700, size).from(0), fixedStream(29, 3, 300, size).from(0)...),
		"and comes back":                 append(fixedStream(30, 1, 900, size).from(0), fixedStream(31, 2, 500, size).from(0)...),
		"and comes back with more of it": append(fixedStream(32, 1, 50, size).from(0), fixedStream(33, 2, 900, size).from(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := Open(t.Context(), bytes.NewReader(append(first.from(0), others...)))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(600*size), length)

			for _, sample := range []int64{0, length - 1} {
				require.NoError(t, decoder.Seek(t.Context(), sample))

				got, err := readAll(t, decoder, 1000)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, first.samples[2*sample:], got)
			}
		})
	}
}

// TestLenOtherStream checks that the length and seeks are those of the stream that a file starts with, and
// that Read plays on into the ones after it.
func TestLenOtherStream(t *testing.T) {
	t.Parallel()

	const size = 80

	first := fixedStream(100, 2, 600, size)

	short := fixedStream(101, 2, 600, size)
	end := noise(102, 2, size/2, 16)
	short.add(end, end.frame(600))

	cut := fixedStream(103, 2, 600, size)
	cut.frames[599] = damaged(cut.frames[599])
	clear(cut.samples[2*599*size:])

	for name, streams := range map[string][]*madeStream{
		"of the same length":            {first, fixedStream(105, 2, 600, size)},
		"that is shorter":               {first, fixedStream(106, 2, 90, size)},
		"that is longer":                {first, fixedStream(107, 2, 2000, size)},
		"with longer blocks":            {first, fixedStream(108, 2, 200, 4*size)},
		"with shorter blocks":           {first, fixedStream(109, 2, 1500, size/4)},
		"of a single frame":             {first, fixedStream(110, 2, 1, size)},
		"after a few frames":            {fixedStream(111, 2, 3, size), fixedStream(112, 2, 600, 3*size)},
		"after a shorter last frame":    {short, fixedStream(113, 2, 600, 2*size)},
		"after a damaged last frame":    {cut, fixedStream(114, 2, 600, size)},
		"with sample numbers":           {first, variableStream(true)},
		"with unmarked sample numbers":  {first, variableStream(false)},
		"after unmarked sample numbers": {variableStream(false), first},
		"twice":                         {first, fixedStream(115, 2, 300, size), fixedStream(116, 2, 900, 2*size)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, want := streams[0].from(0), slices.Clone(streams[0].samples)

			for _, stream := range streams[1:] {
				file, want = append(file, stream.from(0)...), append(want, stream.samples...)
			}

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, _ := decoder.Len()
			require.Equal(t, int64(len(streams[0].samples)/2), length)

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

	first, second := fixedStream(124, 2, frames, size), variableStream(false)

	for at := 1; at <= damages; at++ {
		whole := second.frames[at]

		second.frames[at] = make([]byte, len(whole))

		decoder, err := Open(t.Context(), bytes.NewReader(append(first.from(0), second.from(0)...)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64(frames*size), length, "header of frame %d", at)

		second.frames[at] = whole
	}
}

// TestLenMarker checks that a marker ends the length when damage has destroyed the first frames after it. The numbers
// that are left can go down or on, and nothing else shows the other stream.
func TestLenMarker(t *testing.T) {
	t.Parallel()

	const size = 80

	made := fixedStream(127, 2, 600, size)

	for name, test := range map[string]struct {
		first *madeStream
		other *madeStream
		lost  int
	}{
		"numbers that go down":     {made, fixedStream(128, 2, 400, size), 1},
		"numbers that go on":       {fixedStream(127, 2, 3, size), fixedStream(129, 2, 400, size), 9},
		"after a single frame":     {fixedStream(127, 2, 1, size), fixedStream(130, 2, 400, size), 0},
		"no frame after it":        {made, fixedStream(131, 2, 1, size), 1},
		"blocks of another length": {made, fixedStream(132, 2, 900, 3*size), 2},
	} {
		lost := slices.Concat(test.other.frames[:test.lost]...)
		file := slices.Concat(fixedInfo(size, 0), test.first.from(0), fixedInfo(size, 900*size), make([]byte, len(lost)), test.other.from(test.lost))

		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err, name)

		// The marker ends only the length. Read plays on into the other stream.
		got := play(t, decoder)
		assert.Equal(t, int64(len(test.first.samples)/2), got.length, name)
		assert.Equal(t, test.first.samples, got.samples[:len(test.first.samples)], name)
		assert.Equal(t, int64(len(test.first.frames)+len(test.other.frames)-test.lost), got.stats.Frames, name)
	}
}

// TestLenEarlyMarker checks that a marker in a tag before the stream does not end the length. A search in the first
// frames starts before the tag when no frame comes right after the metadata.
func TestLenEarlyMarker(t *testing.T) {
	t.Parallel()

	made, other := fixedStream(133, 2, 500, 80), fixedStream(149, 2, 400, 80)
	tag := append(flactest.ID3v2{Body: 42, Footer: false}.Bytes()[:10], fixedInfo(80, 1)...)
	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(tag, fixedInfo(80, 0), make([]byte, 100), made.from(0), other.from(1))))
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
		first, other := fixedStream(143, 2, frames, size), fixedStream(144, 2, frames, size)
		half, whole := int64(frames/2*size), int64(frames*size)
		part := slices.Concat(first.frames[:frames/2]...)
		cut := append(slices.Clone(part[:len(part)-50]), make([]byte, 50)...)

		for name, test := range map[string]struct {
			first []byte
			then  []byte
			// lengths holds the lengths without a total in STREAMINFO and with one.
			lengths [2]int64
		}{
			"the whole stream":         {part, first.from(0), [2]int64{whole, whole}},
			"the rest":                 {part, first.from(frames / 2), [2]int64{whole, whole}},
			"the rest after damage":    {cut, first.from(frames / 2), [2]int64{whole, whole}},
			"the rest after a gap":     {part, first.from(frames/2 + 3), [2]int64{whole, whole}},
			"the stream twice":         {first.from(0), first.from(0), [2]int64{whole, whole}},
			"another one of that size": {part, other.from(0), [2]int64{half, half}},
		} {
			for at, total := range []uint64{0, uint64(whole)} {
				info := fixedInfo(size, total)

				// Small reads can end inside the copy.
				file := bytes.NewReader(slices.Concat(info, test.first, info, test.then))

				decoder, err := Open(t.Context(), &hiccupFile{Reader: file, left: 0, size: 50})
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

	made, info := fixedStream(148, 2, frames, 80), fixedInfo(80, frames*80)
	start, rest := slices.Concat(made.frames[:20]...), made.from(20)

	damaged := slices.Clone(info)
	damaged[30] ^= 1

	for name, file := range map[string][]byte{
		"a damaged copy":            slices.Concat(info, start, damaged, rest),
		"joined midway":             slices.Concat(start[len(made.frames[0]):], info, rest),
		"joined midway, and a loss": slices.Concat(start[len(made.frames[0]):], info, made.from(23), slices.Concat(made.frames[100:200]...)),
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

	first, other := fixedStream(141, 2, 1, 160), fixedStream(142, 2, 20, 16)

	decoders := openBoth(t, slices.Concat(streamInfo(44100, 2, 16), first.from(0), fixedInfo(16, 0), other.from(1)))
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

	made := &madeStream{frames: nil, samples: nil}
	for _, number := range []uint64{0, 100, 200, 300, 400, 500, 600, 700, 800, 900, 901} {
		part := noise(number, 1, size, 16)
		made.add(part, part.frame(number))
	}

	decoder, err := Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)

	// The numbers count samples until two in a row show that they count frames.
	for at, want := range map[int]int64{1: 100, 2: 200 * size, 9: 900 * size, 10: 901} {
		decoder.position.found = 1
		decoder.moveTo(place{offset: int64(at * len(made.frames[0])), sample: unknown})
		require.NoError(t, decoder.nextFrame(t.Context(), unknown))

		found, err := decoder.recount(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, found.sample, "frame %d", at)
		assert.Equal(t, decoder.current+decoder.size, decoder.source.offset, "frame %d", at)
	}
}

// TestLenOddBlocks checks that a stream is not cut short when its block size changes although its numbers
// count frames. The index of a sample then seems to go down where the numbers go on. That is no end of the stream, even
// if STREAMINFO says so.
func TestLenOddBlocks(t *testing.T) {
	t.Parallel()

	made := fixedStream(120, 2, 300, 80)
	for number := range uint64(500) {
		part := noise(number, 2, 20, 16)
		made.add(part, part.frame(300+number))
	}

	for _, total := range []uint64{0, 300*80 + 20} {
		decoder, err := Open(t.Context(), bytes.NewReader(append(fixedInfo(80, total), made.from(0)...)))
		require.NoError(t, err)

		length, _ := decoder.Len()
		assert.Equal(t, int64(799*80+20), length, "total %d", total)
	}
}

// TestLenCanceled checks that Open gives the error of a context that ends during any step of the search for
// the end of a stream.
func TestLenCanceled(t *testing.T) {
	t.Parallel()

	file := append(fixedStream(121, 2, 100, 500).from(0), fixedStream(122, 2, 30, 300).from(0)...)

	for checks := 0; ; checks++ {
		_, err := Open(&endingContext{Context: t.Context(), checks: checks}, bytes.NewReader(file))
		if err == nil {
			assert.Greater(t, checks, 20)

			break
		}

		require.ErrorIs(t, err, context.Canceled)
	}
}
