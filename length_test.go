// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// endingContext is a context that is canceled after some checks.
type endingContext struct {
	context.Context //nolint:containedctx // It stands in for the context.

	// checks is the number of checks until it is canceled.
	checks int
}

// Err counts the checks.
func (c *endingContext) Err() error {
	c.checks--
	if c.checks < 0 {
		return context.Canceled
	}

	return nil
}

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

// TestLenRepeat checks that frames that a stream repeats do not end it. The length in STREAMINFO tells them
// from another stream whose first frame does not have the number 0.
func TestLenRepeat(t *testing.T) {
	t.Parallel()

	const (
		frames = 600
		size   = 80
	)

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
		"of a frame near the start":           {again(4, 5), unknownOrRight},
		"of a frame midway":                   {again(300, 301), unknownOrRight},
		"of the last frame":                   {again(frames-1, frames), unknownOrRight},
		"of many frames":                      {again(200, 500), unknownOrRight},
		"of the last frames":                  {again(400, frames), unknownOrRight},
		"of the first frames":                 {again(0, 300), right},
		"before another stream":               {append(again(200, 300), other.from(0)...), unknownOrRight},
		"before one without its first frames": {append(again(200, 300), other.from(3)...), right},
		"before one with sample numbers":      {append(again(200, 300), variableStream(true).from(10)...), right},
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

	const (
		frames = 600
		size   = 80
	)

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

// TestLenWork checks that Open decodes only the end of a file and a few other frames, although the numbers go
// down at every frame.
//
// It checks the context at least once for each frame that it decodes.
func TestLenWork(t *testing.T) {
	t.Parallel()

	const frames = 6000

	made := &madeStream{frames: nil, samples: nil}
	for at := range uint64(frames) {
		part := noise(at, 1, 16, 8)
		made.add(part, part.frame(frames-at))
	}

	_, err := Open(&endingContext{Context: t.Context(), checks: frames / 2}, bytes.NewReader(made.from(0)))
	require.NoError(t, err)
}

// TestLenHeaders checks that finding out what the number of a frame counts reads few of the headers after it,
// although no two numbers in a row show it.
//
// Each header that it reads takes at least one check of the context.
func TestLenHeaders(t *testing.T) {
	t.Parallel()

	const frames = 2000

	made := &madeStream{frames: nil, samples: nil}
	for at := range uint64(frames) {
		part := noise(at, 1, 16, 8)
		made.add(part, part.frame(17*at))
	}

	_, err := Open(&endingContext{Context: t.Context(), checks: 20 * frames}, bytes.NewReader(made.from(0)))
	require.NoError(t, err)
}

// TestLenOddBlocks checks that a stream is not cut short when its block size changes although its numbers
// count frames. The index of a sample then seems to go down where the numbers go on.
func TestLenOddBlocks(t *testing.T) {
	t.Parallel()

	made := fixedStream(120, 2, 300, 80)
	for number := range uint64(500) {
		part := noise(number, 2, 20, 16)
		made.add(part, part.frame(300+number))
	}

	decoder, err := Open(t.Context(), bytes.NewReader(made.from(0)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(799*80+20), length)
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
