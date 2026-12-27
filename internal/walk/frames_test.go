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
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestFormatChange checks that a stream ends before the first frame of another format.
func TestFormatChange(t *testing.T) {
	t.Parallel()

	first := flactest.Noise(8, 2, 50, 16)

	for name, other := range map[string][]byte{
		"channels":  flactest.Noise(9, 1, 50, 16).Frame(1),
		"bit depth": flactest.Noise(9, 2, 50, 24).Frame(1),
		"sample rate": flactest.Header{
			Stored: []byte{49, 48}, Number: 1, BlockSize: flactest.BlockSize8, SampleRate: flactest.SampleRateKilohertz,
			Channels: flactest.Stereo, BitDepth: flactest.BitDepth16, Variable: false,
		}.Frame(flactest.Noise(9, 2, 50, 16).Subframes()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := startStream(t.Context(), bytes.NewReader(slices.Concat(first.Frame(0), other, first.Frame(2))))
			require.NoError(t, err)

			got, err := flactest.ReadAll(walker.Read, 64)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, first.Interleaved(), got)
			assert.True(t, walker.ChangedFormat())

			_, err = walker.Read(make([]int32, 2))
			assert.Equal(t, io.EOF, err)
		})
	}
}

// TestCutBetweenFrames checks that only the length in STREAMINFO tells that whole frames are missing at
// the end.
func TestCutBetweenFrames(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 3, 80)

	for total, want := range map[uint64]error{0: io.EOF, 200: io.EOF, 240: io.EOF, 241: io.ErrUnexpectedEOF} {
		for _, walker := range startBoth(t, append(flactest.FixedInfo(80, total), made.From(0)...)) {
			got, err := flactest.ReadAll(walker.Read, 64)
			require.Equal(t, want, err, "%d samples in STREAMINFO", total)
			assert.Equal(t, made.Samples, got)
			assert.Equal(t, int64(240), walker.Index())
		}
	}
}

// TestDroppedStream checks that a stream that fails with the error of a cut, as a connection that drops
// does, gives that error and not the end.
func TestDroppedStream(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(39, 2, 2, 80)

	for _, kept := range []int{0, 1, 5, 100} {
		stream := append(slices.Clone(made.Frames[0]), made.Frames[1][:kept]...)

		walker, err := startStream(t.Context(), io.MultiReader(bytes.NewReader(stream), iotest.ErrReader(io.ErrUnexpectedEOF)))
		require.NoError(t, err)

		for range 2 {
			_, err = flactest.ReadAll(walker.Read, 64)
			require.ErrorIs(t, err, source.ErrRead)
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		}
	}
}

// TestGap checks the silence for missing frames in each way to number frames, and that a gap too long
// to fill moves the position.
func TestGap(t *testing.T) {
	t.Parallel()

	const (
		frames = 100
		before = 10
	)

	tests := []struct {
		name       string
		metadata   []byte
		step       uint64
		variable   bool
		gone, fill int
	}{
		{"frame numbers", nil, 1, false, 3, 3},
		{"sample numbers", nil, 80, true, 3, 3},
		{"old sample numbers", flactest.VariableInfo(44100, 2, 16), 80, false, 3, 3},
		{"old sample numbers that STREAMINFO denies", flactest.FixedInfo(80, 0), 80, false, 3, 3},
		{"frame numbers that STREAMINFO denies", flactest.VariableInfo(44100, 2, 16), 1, false, 3, 3},
		{"wrong block size in STREAMINFO", flactest.FixedInfo(4096, 0), 1, false, 3, 3},
		{"longest silence", nil, 1, false, 50, 50},
		{"longer gap", nil, 1, false, 51, 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := slices.Clone(tt.metadata)

			var samples []int32

			for at := range uint64(frames) {
				made := flactest.Noise(at, 2, 80, 16)
				samples = append(samples, made.Interleaved()...)

				if at < before || at >= before+uint64(tt.gone) {
					header := made.Header(at * tt.step)
					header.Variable = tt.variable
					stream = append(stream, header.Frame(made.Subframes())...)
				}
			}

			want := slices.Concat(samples[:2*80*before], make([]int32, 2*80*tt.fill), samples[2*80*(before+tt.gone):])

			for _, walker := range startBoth(t, stream) {
				got, err := flactest.ReadAll(walker.Read, 700)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, want, got)
				assert.Equal(t, int64(frames*80), walker.Index())
				assert.Equal(t, Stats{Frames: frames - int64(tt.gone), Resyncs: 0, Silenced: int64(80 * tt.fill)}, walker.Stats)
			}
		})
	}
}

// TestEarlyGap checks a stream that lacks frames after its first one, so that the number of the next
// frame can also count samples. A file is searched before it plays, so only there the gap gives silence.
func TestEarlyGap(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(49, 2, 20, 16)

	for at, walker := range startBoth(t, slices.Concat(flactest.FixedInfo(16, 0), made.Frames[0], made.From(16))) {
		got, err := flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, slices.Concat(made.Samples[:2*16], make([]int32, 2*15*16*at), made.Samples[2*16*16:]), got)
		assert.Equal(t, int64(20*16), walker.Index())
	}
}

// TestRestart checks that a stream whose numbers start again plays on, with silence as long as the
// damaged frames of each part, the last one of a part included. It does not count as cut when it ends at a
// lower index than the length in the first STREAMINFO.
func TestRestart(t *testing.T) {
	t.Parallel()

	first, second := flactest.FixedRecording(32, 2, 5, 80), flactest.FixedRecording(33, 2, 4, 30)
	first.Frames[2], second.Frames[2] = flactest.Damaged(first.Frames[2]), flactest.Damaged(second.Frames[2])
	first.Frames[4] = flactest.Damaged(first.Frames[4])

	want := append(slices.Clone(first.Samples), second.Samples...)
	clear(want[2*2*80 : 2*3*80])
	clear(want[2*4*80 : 2*5*80])
	clear(want[2*(5*80+2*30) : 2*(5*80+3*30)])

	for at, walker := range startBoth(t, slices.Concat(flactest.FixedInfo(80, 5*80), first.From(0), second.From(0))) {
		got, err := flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, want, got)
		assert.Equal(t, int64(4*30), walker.Index())
		assert.Equal(t, Stats{Frames: 6, Resyncs: 3, Silenced: 2*80 + 30}, walker.Stats)

		// Only the file can seek.
		if at == 0 {
			continue
		}

		require.NoError(t, seek(t.Context(), walker, 0))

		got, err = flactest.ReadAll(walker.Read, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, want, got)
	}
}

// TestOgg checks that a stream decodes in Ogg as it does without, whatever the size of the pages, and that seeks
// lead to the same samples. The seek table that it has is wrong for an Ogg file.
func TestOgg(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(200, 2, 60, seekBlock)
	head := flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(flactest.SeekPoint{
		Sample: 30 * seekBlock, Offset: uint64(len(made.Part(0, 30))), BlockSize: seekBlock,
	}))
	native := startBoth(t, append(slices.Clone(head), made.From(0)...))
	want := []outcome{play(native[0]), play(native[1])}

	assert.Len(t, native[1].seekTable, 1)

	for _, segments := range []int{1, 2, 17, 255} {
		t.Run(fmt.Sprintf("%d segments", segments), func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)...)

			walkers := startBoth(t, file)
			for at, walker := range walkers {
				assert.Equal(t, want[at], play(walker))
			}

			walker := walkers[1]
			assert.Empty(t, walker.seekTable)

			random := rand.New(rand.NewPCG(uint64(segments), 0))

			for range 100 {
				sample := random.Int64N(want[1].length + 1)

				require.NoError(t, seek(t.Context(), walker, sample))
				assert.Equal(t, sample, walker.Index())

				got := make([]int32, 2*min(2*seekBlock, want[1].length-sample))

				read, err := walker.Read(got)
				require.Len(t, got, read)
				require.True(t, err == nil || read == 0, "%v", err)
				assert.Equal(t, want[1].samples[2*sample:][:read], got)
				assert.Zero(t, walker.Stats.Resyncs)
			}
		})
	}
}

// TestCopied checks that a read error inside STREAMINFO is given before the marker is taken for one of another stream,
// and that the search goes on after a copy only. It then goes on over a marker in the metadata of the copy, up to the
// next whole frame.
func TestCopied(t *testing.T) {
	t.Parallel()

	made, info := flactest.FixedRecording(145, 2, 25, 80), flactest.Embedded(flactest.FixedInfo(80, 7), make([]byte, 50))
	file := append(slices.Clone(info), made.From(0)...)

	walker := new(Walker)

	walker.Source = source.New(t.Context(), &flactest.HiccupFile{Reader: bytes.NewReader(file), Left: 2, Size: 20})

	_, err := walker.NextHeader(t.Context(), source.NoLimit)
	require.ErrorIs(t, err, source.ErrMarker)
	assert.Len(t, walker.Source.Bytes(), 20, "a walker without a start reads no further")

	blocks, err := metadata.Read(bytes.NewReader(file))
	require.NoError(t, err)

	walker.streamInfo.Channels = 1

	_, err = walker.NextHeader(t.Context(), source.NoLimit)
	require.ErrorIs(t, err, flactest.ErrBroken)

	_, err = walker.NextHeader(t.Context(), source.NoLimit)
	require.ErrorIs(t, err, source.ErrMarker)

	walker.streamInfo = blocks.StreamInfo

	_, err = walker.NextHeader(t.Context(), source.NoLimit)
	require.NoError(t, err)

	file = slices.Concat(info, made.Part(0, 10), info, made.Part(10, 20), flactest.FixedInfo(80, 8), made.From(20))

	walker, err = startFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	walker.Source.StopAtMarkers(0)

	for range 19 {
		require.NoError(t, walker.Next(t.Context(), source.NoLimit))
		require.NoError(t, walker.End())
	}

	require.NoError(t, walker.Next(t.Context(), source.NoLimit))
	require.ErrorIs(t, walker.End(), source.ErrMarker, "a marker after a whole frame counts again")
}

// TestVideoGap checks that the bytes of a video count neither for the frames that are missing between two others nor for
// the size of a frame.
func TestVideoGap(t *testing.T) {
	t.Parallel()

	// Each frame takes up five segments, so most of them go on in a second page.
	made := flactest.FixedRecording(304, 2, 60, 300).Frames
	lost := slices.Repeat([][]byte{make([]byte, len(made[0]))}, 4)

	for name, test := range map[string]struct {
		audio  [][]byte
		broken bool
	}{
		"damaged frames":              {slices.Concat(made[:8], lost, made[12:20]), false},
		"damaged frames, then a jump": {slices.Concat(made[:8], lost, made[24:32]), true},
	} {
		for _, size := range []int{1, 3000, 60_000} {
			walker, err := startStream(t.Context(), bytes.NewReader(flactest.OggVideo(flactest.FixedInfo(300, 0), func(int, int) int { return size }, test.audio)))
			require.NoError(t, err)

			for range 15 {
				require.NoError(t, walker.Next(t.Context(), source.NoLimit))
			}

			assert.Equal(t, test.broken, walker.Position.Broken, "%s, %d", name, size)
		}
	}
}

// TestMarker checks where a search that stops at markers ends. The marker of another stream ends the stream, unless its
// STREAMINFO has a length. The walk then goes on after the marker. In an Ogg file, a marker inside the stream itself does
// not count.
func TestMarker(t *testing.T) {
	t.Parallel()

	const size = 80

	made, other := flactest.FixedRecording(139, 2, 6, size), flactest.FixedInfo(2*size, 0)

	for name, tt := range map[string]struct {
		total  uint64
		frames []int64
		end    error
	}{
		"without a length": {0, []int64{1, 2}, source.ErrMarker},
		// No frame comes right before the marker.
		"with a length": {6 * size, []int64{1, 2, 0, 3, 4, 5}, io.EOF},
	} {
		walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(
			flactest.FixedInfo(size, tt.total), made.Part(0, 3), other, made.From(3),
		)))
		require.NoError(t, err, name)

		walker.Source.StopAtMarkers(walker.First())

		var frames []int64

		for walker.End() == nil {
			require.NoError(t, walker.Next(t.Context(), source.NoLimit), name)

			if walker.End() == nil {
				number := int64(0)
				if walker.Block.HasFrame() {
					number = walker.Position.Last.Number
				}

				frames = append(frames, number)
			}
		}

		assert.Equal(t, tt.frames, frames, name)
		assert.Equal(t, tt.end, walker.End(), name)
	}

	pages := flactest.OggStream{Segments: 5, Serial: flactest.FLACSerial}.Pages(
		flactest.FixedInfo(size, 0), slices.Concat(made.Frames[:3], [][]byte{other}, made.Frames[3:])...,
	)

	walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(pages...)))
	require.NoError(t, err)

	walker.Source.StopAtMarkers(walker.First())

	for number := int64(1); number < 6; number++ {
		require.NoError(t, walker.Next(t.Context(), source.NoLimit))
		assert.Equal(t, number, walker.Position.Last.Number)
	}
}

// TestReadShort checks that a read needs room for one sample of each channel.
func TestReadShort(t *testing.T) {
	t.Parallel()

	walker, err := startStream(t.Context(), bytes.NewReader(flactest.FixedRecording(140, 2, 1, 80).From(0)))
	require.NoError(t, err)

	read, err := walker.Read(make([]int32, 1))
	assert.Zero(t, read)
	assert.Equal(t, io.ErrShortBuffer, err)
}
