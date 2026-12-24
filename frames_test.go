// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestFormatChange checks that a stream ends before the first frame of another format.
func TestFormatChange(t *testing.T) {
	t.Parallel()

	first := noise(8, 2, 50, 16)

	for name, other := range map[string][]byte{
		"channels":  noise(9, 1, 50, 16).frame(1),
		"bit depth": noise(9, 2, 50, 24).frame(1),
		"sample rate": flactest.Header{
			Stored: []byte{49, 48}, Number: 1, BlockSize: flactest.BlockSize8, SampleRate: flactest.SampleRateKilohertz,
			Channels: flactest.Stereo, BitDepth: flactest.BitDepth16, Variable: false,
		}.Frame(noise(9, 2, 50, 16).subframes()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			decoder, err := OpenStream(t.Context(), bytes.NewReader(slices.Concat(first.frame(0), other, first.frame(2))))
			require.NoError(t, err)

			got, err := readAll(t, decoder, 64)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, first.interleaved(), got)

			_, err = decoder.Read(make([]int32, 2))
			assert.Equal(t, io.EOF, err)
		})
	}
}

// TestDamage checks that a damaged frame gives silence of the same length, and that bytes between
// frames cost nothing.
//
// The stream ends in the byte that starts a header, as an ID3v1 tag without a genre does.
func TestDamage(t *testing.T) {
	t.Parallel()

	made := fixedStream(10, 2, 4, 80)
	made.frames[1][100] ^= 1

	stream := slices.Concat(made.frames[0], []byte("\xffjunk"), made.from(1), []byte("\xffTAG\xff"))

	for _, decoder := range openBoth(t, stream) {
		got, err := readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)

		want := slices.Clone(made.samples)
		clear(want[2*80 : 2*160])
		assert.Equal(t, want, got)
		assert.Equal(t, Stats{Frames: 3, Resyncs: 1, Silenced: 80}, decoder.Stats())
	}
}

// TestCutStream checks that a stream that ends inside a frame gives every whole frame, then an error
// that stays, wherever the sync code is whole. The cut frame gives silence once its header is whole.
func TestCutStream(t *testing.T) {
	t.Parallel()

	first, second := noise(13, 2, 80, 16), noise(14, 2, 80, 16)
	whole, last := first.frame(0), second.frame(1)

	for kept := syncSize; kept < len(last); kept++ {
		want := first.interleaved()
		if kept >= len(second.header(1).Bytes()) {
			want = append(want, make([]int32, 2*80)...)
		}

		for _, decoder := range openBoth(t, slices.Concat(whole, last[:kept])) {
			got, err := readAll(t, decoder, 1000)
			require.Equal(t, io.ErrUnexpectedEOF, err)
			assert.Equal(t, want, got, "%d bytes kept", kept)
			assert.Equal(t, int64(len(want)/2), decoder.Position())

			_, err = decoder.Read(make([]int32, 2))
			assert.Equal(t, io.ErrUnexpectedEOF, err)
		}
	}
}

// TestCutBetweenFrames checks that only the length in STREAMINFO tells that whole frames are missing at
// the end.
func TestCutBetweenFrames(t *testing.T) {
	t.Parallel()

	made := fixedStream(29, 2, 3, 80)

	for total, want := range map[uint64]error{0: io.EOF, 200: io.EOF, 240: io.EOF, 241: io.ErrUnexpectedEOF} {
		for _, decoder := range openBoth(t, append(fixedInfo(80, total), made.from(0)...)) {
			got, err := readAll(t, decoder, 64)
			require.Equal(t, want, err, "%d samples in STREAMINFO", total)
			assert.Equal(t, made.samples, got)
			assert.Equal(t, int64(240), decoder.Position())
		}
	}
}

// TestDamagedEnd checks that damaged frames with no whole frame after them give silence too.
func TestDamagedEnd(t *testing.T) {
	t.Parallel()

	made := fixedStream(30, 2, 6, 80)
	made.frames[4][50] ^= 1
	made.frames[5][50] ^= 1

	tests := []struct {
		name            string
		after           []byte
		want            error
		silent, resyncs int
	}{
		{"end of the stream", nil, io.EOF, 2, 0},
		{"a damaged frame of another format", damaged(noise(31, 1, 80, 16).frame(6)), io.EOF, 2, 0},
		{"a damaged frame far ahead", damaged(noise(31, 2, 80, 16).frame(200)), io.EOF, 2, 0},
		{"a damaged frame from before", damaged(noise(31, 2, 80, 16).frame(2)), io.EOF, 2, 0},
		{"a whole frame of another format", noise(31, 1, 80, 16).frame(6), io.EOF, 2, 1},
		{"a cut frame", noise(31, 2, 80, 16).frame(6)[:100], io.ErrUnexpectedEOF, 3, 0},
		{"a cut frame of another format", noise(31, 1, 80, 16).frame(6)[:100], io.ErrUnexpectedEOF, 2, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			want := append(slices.Clone(made.samples[:2*4*80]), make([]int32, 2*80*tt.silent)...)

			for _, decoder := range openBoth(t, slices.Concat(fixedInfo(80, 0), made.from(0), tt.after)) {
				got, err := readAll(t, decoder, 100)
				require.Equal(t, tt.want, err)
				assert.Equal(t, want, got)
				assert.Equal(t, int64(len(want)/2), decoder.Position())
				assert.Equal(t, Stats{Frames: 4, Resyncs: int64(tt.resyncs), Silenced: int64(80 * tt.silent)}, decoder.Stats())
			}
		})
	}
}

// TestDamagedEndLimit checks that the silence at the end of a stream is no longer than in the middle.
func TestDamagedEndLimit(t *testing.T) {
	t.Parallel()

	const (
		size    = 60000
		longest = maxSilentSeconds * 44100
	)

	made := fixedStream(36, 1, 7, size)
	for at := 2; at < 6; at++ {
		made.frames[at] = damaged(made.frames[at])
	}

	for whole, frames := range [][][]byte{made.frames[:6], made.frames} {
		for _, decoder := range openBoth(t, slices.Concat(frames...)) {
			_, err := readAll(t, decoder, 5000)
			require.Equal(t, io.EOF, err)
			assert.Equal(t, int64(len(frames)*size), decoder.Position())
			assert.Equal(t, Stats{Frames: int64(2 + whole), Resyncs: int64(whole), Silenced: longest}, decoder.Stats())
		}
	}
}

// TestOnlyDamage checks that a stream whose only frame is damaged is empty, since no whole frame shows
// what the number of that frame counts.
func TestOnlyDamage(t *testing.T) {
	t.Parallel()

	for _, decoder := range openBoth(t, append(fixedInfo(80, 0), damaged(noise(37, 2, 80, 16).frame(3))...)) {
		got, err := readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)
		assert.Empty(t, got)
	}
}

// TestReadErrorInDamage checks that a stream goes on after a read error as if nothing had failed, wherever the
// error comes.
func TestReadErrorInDamage(t *testing.T) {
	t.Parallel()

	made := fixedStream(38, 2, 5, 80)
	made.frames[2], made.frames[4] = damaged(made.frames[2]), damaged(made.frames[4])

	want := slices.Clone(made.samples)
	clear(want[2*2*80 : 2*3*80])
	clear(want[2*4*80:])

	stream := slices.Concat(made.frames[0], []byte("junk"), made.from(1))

	for at := len(made.frames[0]); at <= len(stream); at++ {
		decoder, err := OpenStream(t.Context(), &steps{{nil, stream[:at]}, {errBroken, nil}, {nil, stream[at:]}})
		require.NoError(t, err)

		got, err := readAll(t, decoder, 64)
		require.ErrorIs(t, err, errBroken)

		rest, err := readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)
		require.Equal(t, want, append(got, rest...), "error after %d bytes", at)
		require.Equal(t, Stats{Frames: 3, Resyncs: 2, Silenced: 160}, decoder.Stats(), "error after %d bytes", at)
	}
}

// TestDroppedStream checks that a stream that fails with the error of a cut, as a connection that drops
// does, gives that error and not the end.
func TestDroppedStream(t *testing.T) {
	t.Parallel()

	made := fixedStream(39, 2, 2, 80)

	for _, kept := range []int{0, 1, 5, 100} {
		stream := append(slices.Clone(made.frames[0]), made.frames[1][:kept]...)

		decoder, err := OpenStream(t.Context(), io.MultiReader(bytes.NewReader(stream), iotest.ErrReader(io.ErrUnexpectedEOF)))
		require.NoError(t, err)

		for range 2 {
			_, err = readAll(t, decoder, 64)
			require.ErrorIs(t, err, errRead)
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
		{"old sample numbers", streamInfo(44100, 2, 16), 80, false, 3, 3},
		{"old sample numbers that STREAMINFO denies", fixedInfo(80, 0), 80, false, 3, 3},
		{"frame numbers that STREAMINFO denies", streamInfo(44100, 2, 16), 1, false, 3, 3},
		{"wrong block size in STREAMINFO", fixedInfo(4096, 0), 1, false, 3, 3},
		{"longest silence", nil, 1, false, 50, 50},
		{"longer gap", nil, 1, false, 51, 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := slices.Clone(tt.metadata)

			var samples []int32

			for at := range uint64(frames) {
				made := noise(at, 2, 80, 16)
				samples = append(samples, made.interleaved()...)

				if at < before || at >= before+uint64(tt.gone) {
					header := made.header(at * tt.step)
					header.Variable = tt.variable
					stream = append(stream, header.Frame(made.subframes())...)
				}
			}

			want := slices.Concat(samples[:2*80*before], make([]int32, 2*80*tt.fill), samples[2*80*(before+tt.gone):])

			for _, decoder := range openBoth(t, stream) {
				got, err := readAll(t, decoder, 700)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, want, got)
				assert.Equal(t, int64(frames*80), decoder.Position())
				assert.Equal(t, Stats{Frames: frames - int64(tt.gone), Resyncs: 0, Silenced: int64(80 * tt.fill)}, decoder.Stats())
			}
		})
	}
}

// TestEarlyGap checks a stream that lacks frames after its first one, so that the number of the next
// frame can also count samples. A file is searched before it plays, so only there the gap gives silence.
func TestEarlyGap(t *testing.T) {
	t.Parallel()

	made := fixedStream(49, 2, 20, 16)

	for at, decoder := range openBoth(t, slices.Concat(fixedInfo(16, 0), made.frames[0], made.from(16))) {
		got, err := readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, slices.Concat(made.samples[:2*16], make([]int32, 2*15*16*at), made.samples[2*16*16:]), got)
		assert.Equal(t, int64(20*16), decoder.Position())
	}
}

// TestRestart checks that a stream whose numbers start again plays on, with silence as long as the
// damaged frames of each part, the last one of a part included. It does not count as cut when it ends at a
// lower index than the length in the first STREAMINFO.
func TestRestart(t *testing.T) {
	t.Parallel()

	first, second := fixedStream(32, 2, 5, 80), fixedStream(33, 2, 4, 30)
	first.frames[2], second.frames[2] = damaged(first.frames[2]), damaged(second.frames[2])
	first.frames[4] = damaged(first.frames[4])

	want := append(slices.Clone(first.samples), second.samples...)
	clear(want[2*2*80 : 2*3*80])
	clear(want[2*4*80 : 2*5*80])
	clear(want[2*(5*80+2*30) : 2*(5*80+3*30)])

	for _, decoder := range openBoth(t, slices.Concat(fixedInfo(80, 5*80), first.from(0), second.from(0))) {
		got, err := readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, want, got)
		assert.Equal(t, int64(4*30), decoder.Position())
		assert.Equal(t, Stats{Frames: 6, Resyncs: 3, Silenced: 2*80 + 30}, decoder.Stats())

		err = decoder.Seek(t.Context(), 0)
		if errors.Is(err, ErrNotSeekable) {
			continue
		}

		require.NoError(t, err)

		got, err = readAll(t, decoder, 64)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, want, got)
	}
}

// TestWaste checks that frames that fail cost a limited amount of work, and that whole frames after
// them play. Work below the limit costs no frame, however often a file is searched.
//
// Each header starts a frame of 8 constant channels that is whole but for its CRC-16. Decoding every
// one of the 20,000 would take minutes.
func TestWaste(t *testing.T) {
	t.Parallel()

	header := flactest.Header{
		Stored: []byte{0xff, 0xfe}, Number: 0, BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRate44100,
		Channels: 7, BitDepth: flactest.BitDepth16, Variable: false,
	}
	made := fixedStream(34, 2, 100, 80)
	crafted := damaged(header.Frame(make([]byte, 8*3)))

	for count, kept := range map[int]int{20: 100, 20000: 50} {
		for _, decoder := range openBoth(t, slices.Concat(made.frames[0], bytes.Repeat(crafted, count), made.from(1))) {
			got, err := readAll(t, decoder, 64)
			require.Equal(t, io.EOF, err)
			require.GreaterOrEqual(t, len(got), 2*80*kept, "%d frames that fail", count)
			assert.Equal(t, made.samples[len(made.samples)-2*80*kept:], got[len(got)-2*80*kept:], "%d frames that fail", count)
		}
	}

	// The first read passes over every whole frame here. A search still finds one, and its number counts frames.
	head := append(fixedInfo(80, 0), bytes.Repeat(crafted, 40)...)
	other := noise(174, 1, 160, 16).frame(3)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(head, other, made.from(50))))
	require.NoError(t, err)
	require.Zero(t, decoder.Stats().Frames)

	_, err = decoder.probe(t.Context(), int64(len(head)), unknown)
	require.NoError(t, err)
	require.Equal(t, io.EOF, decoder.end, "a frame of another format")

	found, err := decoder.probe(t.Context(), int64(len(head)+len(other)), unknown)
	require.NoError(t, err)
	assert.Equal(t, int64(50*80), found.sample)
}
