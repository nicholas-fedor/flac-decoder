// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestDamage checks that a damaged frame gives silence of the same length, and that bytes between
// frames cost nothing.
//
// The stream ends in the byte that starts a header, as an ID3v1 tag without a genre does.
func TestDamage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(10, 2, 4, 80)
	made.Frames[1][100] ^= 1

	stream := slices.Concat(made.Frames[0], []byte("\xffjunk"), made.From(1), []byte("\xffTAG\xff"))

	for _, walker := range startBoth(t, stream) {
		got, err := flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)

		want := slices.Clone(made.Samples)
		clear(want[2*80 : 2*160])
		assert.Equal(t, want, got)
		assert.Equal(t, Stats{Frames: 3, Resyncs: 1, Silenced: 80}, walker.Stats)
	}
}

// TestCutStream checks that a stream that ends inside a frame gives every whole frame, then an error
// that stays, wherever the sync code is whole. The cut frame gives silence once its header is whole.
func TestCutStream(t *testing.T) {
	t.Parallel()

	first, second := flactest.Noise(13, 2, 80, 16), flactest.Noise(14, 2, 80, 16)
	whole, last := first.Frame(0), second.Frame(1)

	// The sync code takes two bytes.
	for kept := 2; kept < len(last); kept++ {
		want := first.Interleaved()
		if kept >= len(second.Header(1).Bytes()) {
			want = append(want, make([]int32, 2*80)...)
		}

		for _, walker := range startBoth(t, slices.Concat(whole, last[:kept])) {
			got, err := flactest.ReadAll(walker.Read, 1000)
			require.Equal(t, io.ErrUnexpectedEOF, err)
			assert.Equal(t, want, got, "%d bytes kept", kept)
			assert.Equal(t, int64(len(want)/2), walker.Index())

			_, err = walker.Read(make([]int32, 2))
			assert.Equal(t, io.ErrUnexpectedEOF, err)
		}
	}
}

// TestDamagedEnd checks that damaged frames with no whole frame after them give silence too.
func TestDamagedEnd(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(30, 2, 6, 80)
	made.Frames[4][50] ^= 1
	made.Frames[5][50] ^= 1

	// Each case has what follows two damaged frames, and how the stream then ends.
	tests := []struct {
		name            string
		after           []byte
		want            error
		silent, resyncs int
	}{
		{"end of the stream", nil, io.EOF, 2, 0},
		{"a damaged frame of another format", flactest.Damaged(flactest.Noise(31, 1, 80, 16).Frame(6)), io.EOF, 2, 0},
		{"a damaged frame far ahead", flactest.Damaged(flactest.Noise(31, 2, 80, 16).Frame(200)), io.EOF, 2, 0},
		{"a damaged frame from before", flactest.Damaged(flactest.Noise(31, 2, 80, 16).Frame(2)), io.EOF, 2, 0},
		{"a whole frame of another format", flactest.Noise(31, 1, 80, 16).Frame(6), io.EOF, 2, 1},
		{"a cut frame", flactest.Noise(31, 2, 80, 16).Frame(6)[:100], io.ErrUnexpectedEOF, 3, 0},
		{"a cut frame of another format", flactest.Noise(31, 1, 80, 16).Frame(6)[:100], io.ErrUnexpectedEOF, 2, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			want := append(slices.Clone(made.Samples[:2*4*80]), make([]int32, 2*80*tt.silent)...)

			for _, walker := range startBoth(t, slices.Concat(flactest.FixedInfo(80, 0), made.From(0), tt.after)) {
				got, err := flactest.ReadAll(walker.Read, 100)
				require.Equal(t, tt.want, err)
				assert.Equal(t, want, got)
				assert.Equal(t, int64(len(want)/2), walker.Index())
				assert.Equal(t, Stats{Frames: 4, Resyncs: int64(tt.resyncs), Silenced: int64(80 * tt.silent)}, walker.Stats)
			}
		})
	}
}

// TestLongDamage checks that damaged frames give silence for all of their samples when it takes longer than the limits for
// frames that are missing without a trace. A seek into the silence gives what a decode from the start gives.
func TestLongDamage(t *testing.T) {
	t.Parallel()

	// Each case damages a range of the frames, which can be quiet ones.
	tests := []struct {
		name         string
		frames, size int
		from, to     int
		quiet        bool
	}{
		{"more than 50 blocks", 200, 80, 20, 180, false},
		{"more than 50 blocks at the end", 200, 80, 20, 200, false},
		{"quiet frames between loud ones", 200, 80, 20, 180, true},
		{"quiet frames at the end", 200, 80, 20, 200, true},
		{"more than 5 seconds", 6, 60000, 1, 5, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			made, total := flactest.FixedRecording(36, 1, tt.frames, tt.size), tt.frames*tt.size

			for at := tt.from; at < tt.to; at++ {
				if tt.quiet {
					made.Frames[at] = flactest.Silence(1, tt.size).ConstantFrame(uint64(at))
				}

				made.Frames[at] = flactest.Damaged(made.Frames[at])
			}

			clear(made.Samples[tt.from*tt.size : tt.to*tt.size])

			info := flactest.VariableInfo(44100, 1, 16)
			ogg := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(info, made.Frames...)

			for name, stream := range map[string][]byte{"native": made.From(0), "ogg": slices.Concat(ogg...)} {
				walkers := startBoth(t, stream)

				for _, walker := range walkers {
					got := play(walker)
					require.Equal(t, io.EOF, got.end, name)
					assert.True(t, slices.Equal(made.Samples, got.samples), name)
					assert.Equal(t, int64((tt.to-tt.from)*tt.size), got.stats.Silenced, name)
				}

				file := walkers[1]
				assert.Equal(t, int64(total), file.Position.Limit.Sample, name)

				for _, sample := range []int{tt.from*tt.size - 1, tt.from * tt.size, tt.to*tt.size - 1} {
					require.NoError(t, seek(t.Context(), file, int64(sample)), name)
					assert.True(t, slices.Equal(made.Samples[sample:], play(file).samples), "%s, sample %d", name, sample)
				}
			}
		})
	}
}

// TestOnlyDamage checks that a stream whose only frame is damaged is empty, since no whole frame shows
// what the number of that frame counts.
func TestOnlyDamage(t *testing.T) {
	t.Parallel()

	for _, walker := range startBoth(t, append(flactest.FixedInfo(80, 0), flactest.Damaged(flactest.Noise(37, 2, 80, 16).Frame(3))...)) {
		got, err := flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)
		assert.Empty(t, got)
	}
}

// TestReadErrorInDamage checks that a stream goes on after a read error as if nothing had failed, wherever the
// error comes.
func TestReadErrorInDamage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(38, 2, 5, 80)
	made.Frames[2], made.Frames[4] = flactest.Damaged(made.Frames[2]), flactest.Damaged(made.Frames[4])

	want := slices.Clone(made.Samples)
	clear(want[2*2*80 : 2*3*80])
	clear(want[2*4*80:])

	stream := slices.Concat(made.Frames[0], []byte("junk"), made.From(1))

	for at := len(made.Frames[0]); at <= len(stream); at++ {
		walker, err := startStream(t.Context(), &flactest.Steps{
			{Err: nil, Data: stream[:at]},
			{Err: flactest.ErrBroken, Data: nil},
			{Err: nil, Data: stream[at:]},
		})
		require.NoError(t, err)

		got, err := flactest.ReadAll(walker.Read, 64)
		require.ErrorIs(t, err, flactest.ErrBroken)

		rest, err := flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)
		require.Equal(t, want, append(got, rest...), "error after %d bytes", at)
		require.Equal(t, Stats{Frames: 3, Resyncs: 2, Silenced: 160}, walker.Stats, "error after %d bytes", at)
	}
}

// TestWaste checks that frames that fail cost a limited amount of work, and that whole frames after
// them play. Work below the limit costs no frame, however often a file is searched.
//
// Each header starts a frame of 8 constant channels that is whole but for its CRC-16. Decoding every
// one of the 20,000 would take minutes.
func TestWaste(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(34, 2, 100, 80)
	crafted := flactest.Damaged(flactest.LongHeader(0).Frame(make([]byte, 8*3)))

	for count, kept := range map[int]int{20: 100, 20000: 50} {
		for _, walker := range startBoth(t, slices.Concat(made.Frames[0], bytes.Repeat(crafted, count), made.From(1))) {
			got, err := flactest.ReadAll(walker.Read, 64)
			require.Equal(t, io.EOF, err)
			require.GreaterOrEqual(t, len(got), 2*80*kept, "%d frames that fail", count)
			assert.Equal(t, made.Samples[len(made.Samples)-2*80*kept:], got[len(got)-2*80*kept:], "%d frames that fail", count)
		}
	}

	// The first read passes over every whole frame here. A search still finds one, and its number counts frames.
	head := append(flactest.FixedInfo(80, 0), bytes.Repeat(crafted, 40)...)
	other := flactest.Noise(174, 1, 160, 16).Frame(3)

	walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(head, other, made.From(50))))
	require.NoError(t, err)
	require.Zero(t, walker.Stats.Frames)

	_, err = walker.Probe(t.Context(), int64(len(head)), source.NoLimit)
	require.NoError(t, err)
	require.Equal(t, io.EOF, walker.End(), "a frame of another format")

	found, err := walker.Probe(t.Context(), int64(len(head)+len(other)), source.NoLimit)
	require.NoError(t, err)
	assert.Equal(t, int64(50*80), found.Sample)
}

// TestWorkFailed checks that only the bytes at hand count for a frame that fails. The frame before it is long. Each
// byte counts once more when the search passes over it, and so do the samples that the header gives.
func TestWorkFailed(t *testing.T) {
	t.Parallel()

	const samples = 65535

	// Without STREAMINFO, nothing gives the bit depth of these.
	bare := flactest.LongHeader(1)
	bare.BitDepth = 0

	for name, tt := range map[string]struct {
		failed []byte
		count  int
	}{
		"no bit depth": {bytes.Repeat(bare.Bytes(), 10), 10},
		"cut":          {append(flactest.LongStart(1), 1, 1, 1), 1},
	} {
		file := slices.Concat(flactest.Noise(217, 2, 4000, 16).Frame(0), tt.failed)

		walker, err := startStream(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		before := walker.Source.Work.Done

		require.NoError(t, walker.Next(t.Context(), source.NoLimit))
		assert.Equal(t, int64(tt.count*samples+2*len(tt.failed)), walker.Source.Work.Done-before, name)
	}
}

// TestOggDamage damages the same bytes of a stream in Ogg and without. Both have to decode to the same samples, and
// count the same damage.
func TestOggDamage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(201, 2, 30, seekBlock)
	head := flactest.FixedInfo(seekBlock, 30*seekBlock)
	native := append(slices.Clone(head), made.From(0)...)

	for _, segments := range []int{1, 4, 60} {
		t.Run(fmt.Sprintf("%d segments", segments), func(t *testing.T) {
			t.Parallel()

			pages := flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
			places := flactest.OggPlaces(pages)
			require.Len(t, places, len(native))

			random := rand.New(rand.NewPCG(uint64(segments), 1))

			for range 60 {
				plain, wrapped := slices.Clone(native), slices.Concat(pages...)

				for range 1 + random.IntN(3) {
					at := len(head) + random.IntN(len(native)-len(head))
					change := byte(1 + random.IntN(255))

					plain[at] ^= change
					wrapped[places[at]] ^= change
				}

				want, got := startBoth(t, plain), startBoth(t, wrapped)
				for at := range want {
					assert.Equal(t, play(want[at]), play(got[at]))
				}

				length := want[1].Position.Limit.Sample
				sample := random.Int64N(length + 1)

				require.NoError(t, seek(t.Context(), want[1], sample))
				require.NoError(t, seek(t.Context(), got[1], sample))
				assert.Equal(t, play(want[1]), play(got[1]), "after a seek to %d", sample)
			}
		})
	}
}

// TestStartWaste checks that a damaged frame before the first whole one counts from where it starts, also when it has
// cost so much work that the search leaves out the bytes after it. Those would show frames that the stream never had.
func TestStartWaste(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(71, 2, 60, 80)

	walker := new(Walker)
	walker.Source = source.New(t.Context(), bytes.NewReader(flactest.Damaged(made.Frames[50])))
	walker.streamInfo = metadata.StreamInfo{SampleRate: 44100, Channels: 2, BitDepth: 16}
	walker.Position.Step, walker.Position.LargestFrame = 80, 10

	header, err := walker.NextHeader(t.Context(), source.NoLimit)
	require.NoError(t, err)

	walker.waste = 2 * maxWaste
	require.ErrorIs(t, walker.decodeFrame(header), errDamaged)
	require.Positive(t, walker.Source.Place().Offset)

	header.Number++
	assert.Zero(t, walker.Position.Pass(header, 1<<20, 1))
}

// TestStartJoinedInDamage checks that a stream that is joined midway starts without silence for frames that it never had.
// Damaged frames can come first, or the rest of a frame that is far larger than the ones after it.
func TestStartJoinedInDamage(t *testing.T) {
	t.Parallel()

	const size, whole = 80, 120

	loud, quiet := flactest.FixedRecording(65, 2, 160, size), flactest.FixedRecording(66, 2, 160, size)

	for number := whole; number < 160; number++ {
		quiet.Frames[number] = flactest.Silence(2, size).ConstantFrame(uint64(number))
	}

	clear(quiet.Samples[whole*2*size:])

	headless := slices.Clone(quiet.Frames[whole-5 : whole])
	for at, frame := range headless {
		headless[at] = slices.Concat([]byte{0}, frame[1:])
	}

	damaged := slices.Clone(loud.Frames[80:whole])
	for at, frame := range damaged {
		damaged[at] = flactest.Damaged(frame)
	}

	// Each case has the bytes before the first whole frame.
	for name, tt := range map[string]struct {
		made   *flactest.Recording
		before []byte
	}{
		"before damaged frames":       {loud, slices.Concat(damaged...)},
		"in a loud frame":             {quiet, quiet.Frames[whole-1][30:]},
		"before loud damaged headers": {quiet, slices.Concat(headless...)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(flactest.FixedInfo(size, 0), tt.before, tt.made.From(whole))) {
				assert.Equal(t, int64(whole*size), walker.Index())

				got := play(walker)
				assert.True(t, slices.Equal(tt.made.Samples[whole*2*size:], got.samples))
				assert.Zero(t, got.stats.Silenced)
			}
		})
	}
}
