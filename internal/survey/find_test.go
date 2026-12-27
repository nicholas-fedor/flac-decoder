// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"context"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// TestSeekForeign checks that a seek finds the samples of the stream around foreign frames, whatever numbers and blocks
// those have. A seek to a sample that they replace goes on to the next one that Read gives.
func TestSeekForeign(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		strays strays
		// next is where a seek to the sixth sample of the first frame replaced leads.
		next int64
	}{
		"past the end of the stream":     {strays{600, 300, 10, 900, 80}, 24800},
		"near its end":                   {strays{600, 550, 10, 900, 80}, 44800},
		"from past the end to its end":   {strays{600, 300, 10, 595, 80}, 24800},
		"larger blocks":                  {strays{600, 300, 10, 900, 160}, 24800},
		"larger blocks, lower numbers":   {strays{600, 50, 10, 20, 160}, 4005},
		"smaller blocks":                 {strays{600, 50, 10, 20, 16}, 4005},
		"smaller blocks, higher numbers": {strays{600, 50, 10, 200, 40}, 4800},
		"higher numbers":                 {strays{600, 300, 10, 500, 80}, 24800},
		"lower numbers":                  {strays{600, 300, 10, 100, 80}, 24005},
		"numbers of frames after them":   {strays{600, 300, 20, 310, 80}, 24005},
		"numbers of frames before them":  {strays{600, 300, 20, 285, 80}, 24005},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made, audio := test.strays.parts()

			for _, total := range []uint64{0, uint64(test.strays.frames * partBlock)} {
				info := flactest.FixedInfo(partBlock, total)

				for _, file := range [][]byte{
					slices.Concat(info, slices.Concat(audio...)),
					slices.Concat(flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(info, audio...)...),
				} {
					walker, err := openFile(t.Context(), bytes.NewReader(file))
					require.NoError(t, err)

					for sample := int64(0); sample < int64(len(made.Samples)/2); sample += 1597 {
						if at := int(sample / partBlock); at >= test.strays.at && at < test.strays.at+test.strays.long {
							continue
						}

						// The walker can stand on a foreign frame, or right after one.
						require.NoError(t, Find(t.Context(), walker, int64(test.strays.at-2)*partBlock))

						_, err = walker.Read(make([]int32, 2*(sample%7000+1)))
						require.NoError(t, err)

						requireAt(t, walker, made, sample, "after a read")
						require.NoError(t, Find(t.Context(), walker, 0))
						requireAt(t, walker, made, sample, "from the start")
					}

					require.NoError(t, Find(t.Context(), walker, int64(test.strays.at*partBlock+5)))
					assert.Equal(t, test.next, walker.Index())

					require.NoError(t, Find(t.Context(), walker, walker.Position.Limit.Sample))
					assert.Equal(t, int64(len(made.Samples)/2), walker.Index())

					_, err = walker.Read(make([]int32, 2))
					assert.Equal(t, io.EOF, err)
				}
			}
		})
	}
}

// TestSeekAfterRepeat checks that a walker that has passed a repeat of some frames still finds the samples
// before it. Going on from the repeat would give silence for the frames that it leaves out.
func TestSeekAfterRepeat(t *testing.T) {
	t.Parallel()

	const size = 500

	made := flactest.FixedRecording(49, 2, 20, size)
	file := slices.Concat(made.Part(0, 10), made.Part(2, 4), made.From(10))

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	// The walker then stands on the second copy of frame 3.
	_, err = walker.Read(make([]int32, 2*12*size))
	require.NoError(t, err)
	require.Equal(t, int64(4*size), walker.Index())

	require.NoError(t, Find(t.Context(), walker, 5*size))

	samples := make([]int32, 2*size)

	_, err = walker.Read(samples)
	require.NoError(t, err)
	assert.Equal(t, made.Samples[2*5*size:2*6*size], samples)
	assert.Zero(t, walker.Stats.Silenced)
}

// TestSeekUnseen checks that a seek finds foreign frames that Measure has not looked at, by what is wrong with their
// numbers or their blocks. The other seeks then know them.
func TestSeekUnseen(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		strays strays
		total  uint64
		sample int64
	}{
		"foreign frames, then a jump":   {strays{1200, 200, 40, 1040, 80}, 0, 21280},
		"a jump back into the stream":   {strays{1200, 400, 160, 500, 80}, 0, 44880},
		"a number past the end":         {strays{1024, 678, 217, 853, 80}, 1024 * partBlock, 79168},
		"a block of another size alone": {strays{1200, 400, 40, 500, 160}, 0, 42040},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made, audio := test.strays.parts()
			file := append(flactest.FixedInfo(partBlock, test.total), slices.Concat(audio...)...)

			walker, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)
			require.Empty(t, walker.Parts, "Measure has seen them")

			requireAt(t, walker, made, test.sample, "first seek")
			require.NotEmpty(t, walker.Parts)

			first := walker.Stats

			known, err := openFile(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			known.Parts = walker.Parts

			requireAt(t, known, made, test.sample, "with the parts")
			assert.Equal(t, known.Stats, first, "the search counts nothing")

			random := rand.New(rand.NewPCG(3, 4))
			for range 100 {
				at := random.IntN(test.strays.frames)
				if at < test.strays.at || at >= test.strays.at+test.strays.long {
					requireAt(t, walker, made, int64(at*partBlock+7), "later seek")
				}
			}
		})
	}
}

// TestSeekUnseenFailure checks that a seek that fails while it reads the headers leaves the walker where it was. The
// next one works.
func TestSeekUnseenFailure(t *testing.T) {
	t.Parallel()

	made, audio := strays{1200, 200, 40, 1040, 80}.parts()
	file := append(flactest.FixedInfo(partBlock, 0), slices.Concat(audio...)...)
	whole := &endingContext{Context: t.Context(), checks: math.MaxInt}

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, Find(t.Context(), walker, 1003))
	require.NoError(t, Find(whole, walker, 21280))

	needed := math.MaxInt - whole.checks
	require.Greater(t, needed, 1000, "it reads every header")

	for _, checks := range []int{0, 1, 10, needed / 2, needed - 1} {
		walker, err = openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)
		require.NoError(t, Find(t.Context(), walker, 1003))

		err = Find(&endingContext{Context: t.Context(), checks: checks}, walker, 21280)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, int64(1003), walker.Index())
		require.Equal(t, checks == needed-1, len(walker.Parts) > 0, "it keeps what it has found out")

		got := make([]int32, 2*300)

		_, err = walker.Read(got)
		require.NoError(t, err)
		require.Equal(t, made.Samples[2*1003:2*1303], got)
		requireAt(t, walker, made, 21280, "next seek")
	}
}

// TestSeekUnseenStream checks seeks in a file where Measure has seen neither the foreign frames nor the start of another
// stream, since that one lacks its first frames. An index past the end of the first stream then leads into the other.
func TestSeekUnseenStream(t *testing.T) {
	t.Parallel()

	made, audio := strays{1200, 200, 40, 1040, 80}.parts()
	other := flactest.FixedRecording(162, 2, 3000, partBlock)
	info := flactest.FixedInfo(partBlock, 0)

	walker, err := openFile(t.Context(), bytes.NewReader(slices.Concat(info, slices.Concat(audio...), flactest.FixedInfo(partBlock, 7), other.From(1300))))
	require.NoError(t, err)
	require.Empty(t, walker.Parts, "Measure has seen them")

	require.Equal(t, int64(3000*partBlock), walker.Position.Limit.Sample, "Measure has seen the other stream")

	for _, number := range []int64{266, 100, 1199, 700, 250} {
		requireAt(t, walker, made, number*partBlock+9, "first stream")
	}

	require.NotEmpty(t, walker.Parts)

	for _, number := range []int64{1300, 2999, 2000} {
		requireAt(t, walker, other, number*partBlock+9, "other stream")
	}
}

// TestSeekCutForeign checks that a seek past foreign frames that start at 0 still shows that the file was cut. A Read
// through them takes them for another stream, which has no known length.
func TestSeekCutForeign(t *testing.T) {
	t.Parallel()

	made, audio := strays{1200, 200, 40, 0, 80}.parts()

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 5000*partBlock), slices.Concat(audio...)...)))
	require.NoError(t, err)

	require.Equal(t, int64(1200*partBlock), walker.Position.Limit.Sample)
	require.Empty(t, walker.Parts, "Measure has seen them")

	requireAt(t, walker, made, 250*partBlock, "after them")
	require.NotEmpty(t, walker.Parts)
	assert.Equal(t, io.ErrUnexpectedEOF, play(walker).end)

	require.NoError(t, Find(t.Context(), walker, 0))
	assert.Equal(t, io.EOF, play(walker).end)
}

// TestSeekPastGap checks that a seek does not read every header only because Read has passed a gap or a repeat.
func TestSeekPastGap(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(163, 2, 3000, partBlock)

	for name, start := range map[string][]byte{
		"a gap":    slices.Concat(made.Part(0, 900), made.From(1000)),
		"a repeat": slices.Concat(made.Part(0, 900), made.From(880)),
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, 0), start...)))
		require.NoError(t, err)
		require.Empty(t, walker.Parts, "Measure has seen it")
		require.NoError(t, Find(t.Context(), walker, 890*partBlock))

		_, err = walker.Read(make([]int32, 2*150*partBlock))
		require.NoError(t, err)

		for _, sample := range []int64{walker.Index() + 9*partBlock, 2500 * partBlock} {
			requireAt(t, walker, made, sample, name)
			assert.Empty(t, walker.Parts, name)
		}
	}
}

// TestSeekWhole checks that seeks do not read every header where the numbers fit together. They do in a stream with
// damaged frames too, since the bytes show how many there were.
func TestSeekWhole(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(160, 2, 1200, partBlock)

	harmed := slices.Clone(made.Frames)
	for at := 7; at < len(harmed); at += 30 {
		harmed[at], harmed[at+1] = flactest.Damaged(harmed[at]), flactest.Damaged(harmed[at+1])
	}

	// The frames that are lost here are far smaller than the one before them or the one after them.
	quiet := slices.Clone(made.Frames)
	for at := 400; at < 600; at++ {
		quiet[at] = flactest.Silence(2, partBlock).ConstantFrame(uint64(at))
		if at < 410 || at >= 590 {
			quiet[at] = flactest.Damaged(quiet[at])
		}
	}

	info, mono := flactest.FixedInfo(partBlock, 0), flactest.FixedRecording(166, 1, 610, partBlock).From(600)

	for name, file := range map[string][]byte{
		"whole":                       append(slices.Clone(info), made.From(0)...),
		"damaged":                     append(slices.Clone(info), slices.Concat(harmed...)...),
		"damaged where it is quiet":   append(slices.Clone(info), slices.Concat(quiet...)...),
		"a short last one":            slices.Concat(info, made.From(0), flactest.Noise(161, 2, 30, 16).Frame(1200)),
		"one frame lacking":           slices.Concat(info, made.Part(0, 600), made.From(601)),
		"variable":                    append(flactest.VariableInfo(44100, 2, 16), flactest.VariableRecording(true).From(0)...),
		"variable, wrongly described": append(slices.Clone(info), flactest.VariableRecording(true).From(0)...),
		"old variable":                append(flactest.VariableInfo(44100, 2, 16), flactest.VariableRecording(false).From(0)...),
		"joined midway":               made.From(300),
		"another stream":              slices.Concat(info, made.From(0), info, flactest.FixedRecording(162, 2, 1200, partBlock).From(0)),
		"another format inside":       slices.Concat(info, made.Part(0, 600), mono, made.From(610)),
	} {
		walker, err := openFile(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		length := walker.Position.Limit.Sample
		random := rand.New(rand.NewPCG(5, 6))

		for range 60 {
			require.NoError(t, Find(t.Context(), walker, random.Int64N(length)))
			require.Empty(t, walker.Parts, name)
		}

		require.NoError(t, Find(t.Context(), walker, length))
		require.Empty(t, walker.Parts, name)
	}
}

// TestSeekManyStretches checks seeks in a stream with many foreign parts. Each seek finds its sample.
func TestSeekManyStretches(t *testing.T) {
	t.Parallel()

	const frames = 1200

	made, foreign := flactest.FixedRecording(158, 2, frames, partBlock), flactest.FixedRecording(159, 2, 2000, partBlock)
	audio := slices.Clone(made.Frames)

	for at := 100; at < frames-50; at += 50 {
		copy(audio[at:at+4], foreign.Frames[1300+at/50:])
	}

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, frames*partBlock), slices.Concat(audio...)...)))
	require.NoError(t, err)

	for at := range frames {
		if at < 100 || at >= frames-50 || at%50 > 3 {
			requireAt(t, walker, made, int64(at*partBlock+3), "between them")
		}
	}

	// Measure jumps over this part of the file. The last stretch that a seek tells apart there is foreign.
	stray := foreign.Frames[550:551]
	audio = slices.Concat(made.Frames[:500], stray, made.Frames[500:600], slices.Repeat(stray, 125), made.Frames[600:])

	walker, err = openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(partBlock, frames*partBlock), slices.Concat(audio...)...)))
	require.NoError(t, err)
	require.Empty(t, walker.Parts)
	requireAt(t, walker, made, 601*partBlock, "after the foreign frames")
	requireAt(t, walker, made, 550*partBlock, "after one with the same number")
}

// TestSeekEnd checks that a seek to the length goes on from the last frame, and stops before another stream.
func TestSeekEnd(t *testing.T) {
	t.Parallel()

	const size = 500

	first, second := flactest.FixedRecording(42, 2, 20, size), flactest.FixedRecording(43, 2, 20, size)

	walker, err := openFile(t.Context(), bytes.NewReader(append(first.From(0), second.From(0)...)))
	require.NoError(t, err)
	require.NoError(t, Find(t.Context(), walker, 20*size-1))
	require.NoError(t, Find(t.Context(), walker, 20*size))

	samples := make([]int32, 2)

	_, err = walker.Read(samples)
	require.NoError(t, err)
	assert.Equal(t, second.Samples[:2], samples)
}

// TestSeekGapStats checks that a seek into a gap counts the bytes passed over before the next frame, as a decode from
// the start does. One that is canceled there counts nothing.
func TestSeekGapStats(t *testing.T) {
	t.Parallel()

	made, foreign := flactest.FixedRecording(158, 2, 600, partBlock), flactest.FixedRecording(159, 2, 110, partBlock)
	file := slices.Concat(
		flactest.FixedInfo(partBlock, 0), made.Part(0, 300), foreign.From(100), make([]byte, 5000), made.From(330),
	)

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, Find(t.Context(), walker, 325*partBlock))

	// Measure has given the first frame.
	want := walk.Stats{Frames: 2, Resyncs: 1, Silenced: 5 * partBlock}
	assert.Equal(t, want, walker.Stats)

	canceled := &endingContext{Context: t.Context(), checks: 0}
	require.ErrorIs(t, Find(canceled, walker, 325*partBlock), context.Canceled)
	assert.Equal(t, want, walker.Stats)
}
