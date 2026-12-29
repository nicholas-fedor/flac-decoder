// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// run is what a walker gives in one format.
type run struct {
	// samples holds the samples.
	samples []int32
	// info is the format.
	info Info
	// declared is the STREAMINFO at the first sample.
	declared metadata.StreamInfo
	// start is the index of the first sample.
	start int64
}

// playRuns plays a stream to its end, through every format.
//
// Parameters:
//   - walker: the walker.
//
// Returns:
//   - []run: what it gives in each format.
//   - error: how the stream ends, or [io.ErrNoProgress] when a change of format brings no samples.
func playRuns(walker *Walker) ([]run, error) {
	var runs []run

	for {
		next := run{samples: nil, info: walker.Info(), declared: walker.StreamInfo(), start: walker.Index()}
		samples, err := flactest.ReadAll(walker.Read, 100*next.info.Channels)

		next.samples = samples
		runs = append(runs, next)

		if !errors.Is(err, ErrFormatChanged) {
			return runs, err
		}

		// Only a seek can lead right before a change.
		if len(samples) == 0 && len(runs) > 1 {
			return runs, io.ErrNoProgress
		}
	}
}

// readOn reads some samples, in small parts.
//
// Parameters:
//   - walker: the walker.
//   - groups: the number of samples of each channel.
//   - changes: the number of changes of format to go past.
//
// Returns:
//   - error: an error other than a change of format.
func readOn(walker *Walker, groups, changes int) error {
	for groups > 0 || changes > 0 {
		channels := walker.Info().Channels

		read, err := walker.Read(make([]int32, min(max(groups, 1), 40)*channels))
		if errors.Is(err, ErrFormatChanged) {
			changes--
		} else if err != nil {
			return err
		}

		groups -= read / channels
	}

	return nil
}

// cancelSeek seeks with a context that is canceled.
//
// Parameters:
//   - ctx: the parent of that context.
//   - walker: the walker.
//
// Returns:
//   - error: the error of the seek.
func cancelSeek(ctx context.Context, walker *Walker) error {
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	return seek(canceled, walker, 100)
}

// declare returns the start of a 24-bit stream at 48 kHz with 80 samples in each frame.
//
// Parameters:
//   - channels: the number of channels.
//   - samples: the length of the stream.
//
// Returns:
//   - metadata.StreamInfo: what the stream declares.
//   - []byte: the marker and the metadata.
func declare(channels int, samples uint64) (metadata.StreamInfo, []byte) {
	fields := flactest.StreamInfo{
		Samples: samples, SampleRate: 48000, MinBlockSize: 80, MaxBlockSize: 80, Channels: byte(channels - 1), BitDepth: 23,
	}

	return metadata.StreamInfo{
		Samples: int64(samples), SampleRate: 48000, MinBlockSize: 80, MaxBlockSize: 80, Channels: channels, BitDepth: 24,
	}, flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Body: fields.Bytes()})
}

// TestFormatChange checks that a stream gives an error once where the format changes, and then goes on with the samples
// of the new one. The numbers of the frames go on here.
func TestFormatChange(t *testing.T) {
	t.Parallel()

	first, last := flactest.Noise(8, 2, 50, 16), flactest.Noise(10, 2, 50, 16)
	usual := Info{SampleRate: 44100, Channels: 2, BitDepth: 16}
	mono, deep, slow := flactest.Noise(9, 1, 50, 16), flactest.Noise(9, 2, 50, 24), flactest.Noise(9, 2, 50, 16)

	// Each case has the frame of another format, its samples and that format.
	for name, tt := range map[string]struct {
		other   []byte
		samples []int32
		info    Info
	}{
		"channels":  {mono.Frame(1), mono.Interleaved(), Info{SampleRate: 44100, Channels: 1, BitDepth: 16}},
		"bit depth": {deep.Frame(1), deep.Interleaved(), Info{SampleRate: 44100, Channels: 2, BitDepth: 24}},
		"sample rate": {flactest.Header{
			Stored: []byte{49, 48}, Number: 1, BlockSize: flactest.BlockSize8, SampleRate: flactest.SampleRateKilohertz,
			Channels: flactest.Stereo, BitDepth: flactest.BitDepth16, Variable: false,
		}.Frame(slow.Subframes()), slow.Interleaved(), Info{SampleRate: 48000, Channels: 2, BitDepth: 16}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(first.Frame(0), tt.other, last.Frame(2))) {
				var none metadata.StreamInfo

				runs, err := playRuns(walker)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, []run{
					{first.Interleaved(), usual, none, 0}, {tt.samples, tt.info, none, 50}, {last.Interleaved(), usual, none, 100},
				}, runs)
				assert.Equal(t, Stats{Frames: 3, Resyncs: 0, Silenced: 0}, walker.Stats)

				_, err = walker.Read(make([]int32, 2))
				assert.Equal(t, io.EOF, err)
			}
		})
	}
}

// TestFormatChangeStream checks that the walker goes on with a stream of another format, natively and in Ogg. The index
// starts again with the numbers of that stream, whose STREAMINFO also gives what its headers leave out.
func TestFormatChangeStream(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(71, 2, 6, size), new(flactest.Recording)
	third := flactest.FixedRecording(73, 2, 4, size)

	for number := range uint64(5) {
		samples := flactest.Noise(720+number, 1, size, 24)
		header := samples.Header(number)
		header.SampleRate, header.BitDepth = 0, 0

		second.Add(samples, header)
	}

	declared, start := declare(1, 5*size)
	head := flactest.FixedInfo(size, 6*size)
	usual := metadata.StreamInfo{
		Samples: 6 * size, SampleRate: 44100, MinBlockSize: size, MaxBlockSize: size, Channels: 2, BitDepth: 16,
	}

	pages := func(serial uint32, head []byte, frames [][]byte) []byte {
		return slices.Concat(flactest.OggStream{Segments: 3, Serial: serial}.Pages(head, frames...)...)
	}

	// The third stream has no STREAMINFO, so that of the second one stays.
	want := []run{
		{first.Samples, Info{SampleRate: 44100, Channels: 2, BitDepth: 16}, usual, 0},
		{second.Samples, Info{SampleRate: 48000, Channels: 1, BitDepth: 24}, declared, 0},
		{third.Samples, Info{SampleRate: 44100, Channels: 2, BitDepth: 16}, declared, 0},
	}

	for name, tt := range map[string]struct {
		file []byte
		want []run
	}{
		"native":                 {slices.Concat(head, first.From(0), start, second.From(0), third.From(0)), want},
		"ogg after a native one": {slices.Concat(head, first.From(0), []byte("junk"), pages(flactest.FLACSerial, start, second.Frames)), want[:2]},
		"ogg": {slices.Concat(
			pages(flactest.FLACSerial, head, first.Frames), pages(flactest.LaterSerial, start, second.Frames),
		), want[:2]},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, tt.file) {
				runs, err := playRuns(walker)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, tt.want, runs)
				assert.Zero(t, walker.Stats.Silenced)
			}
		})
	}
}

// TestFormatChangeJoined checks that a stream of another format that lacks its first frames starts at the index of the
// first one that is left, with no silence.
func TestFormatChangeJoined(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(74, 2, 6, size), flactest.FixedRecording(75, 1, 40, size)

	head := append(flactest.FixedInfo(size, 0), first.From(0)...)

	for _, walker := range startBoth(t, append(slices.Clone(head), second.From(30)...)) {
		require.NoError(t, readOn(walker, 6*size, 1))
		assert.Equal(t, timeline.Place{Offset: int64(len(head)), Sample: 30 * size, Stream: int64(len(first.From(0)))}, walker.Past())
	}

	for _, walker := range startBoth(t, append(slices.Clone(head), second.From(30)...)) {
		runs, err := playRuns(walker)
		require.Equal(t, io.EOF, err)
		require.Len(t, runs, 2)
		assert.Equal(t, int64(30*size), runs[1].start)
		assert.Equal(t, second.Samples[30*size:], runs[1].samples)
		assert.Zero(t, walker.Stats.Silenced)
	}
}

// TestFormatChangeDamage checks that damaged frames after the first one of the new format give silence.
func TestFormatChangeDamage(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(76, 2, 6, size), flactest.FixedRecording(77, 1, 6, size)
	want := slices.Clone(second.Samples)

	clear(want[2*size : 4*size])

	file := slices.Concat(flactest.FixedInfo(size, 0), first.From(0), second.Part(0, 2),
		flactest.Damaged(second.Frames[2]), flactest.Damaged(second.Frames[3]), second.From(4))

	for _, walker := range startBoth(t, file) {
		runs, err := playRuns(walker)
		require.Equal(t, io.EOF, err)
		require.Len(t, runs, 2)
		assert.Equal(t, want, runs[1].samples)
		assert.Equal(t, Stats{Frames: 10, Resyncs: 1, Silenced: 2 * size}, walker.Stats)
	}
}

// TestFormatChangeSeek checks that a seek goes back to the format that the file starts with, from every format and from
// right before a change. A seek that fails changes nothing.
func TestFormatChangeSeek(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(78, 2, 6, size), flactest.FixedRecording(79, 1, 5, size)
	_, start := declare(1, 5*size)

	open := func(t *testing.T) *Walker {
		t.Helper()

		walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(
			flactest.FixedInfo(size, 6*size), first.From(0), start, second.From(0), first.From(0),
		)))
		require.NoError(t, err)

		return walker
	}

	want, err := playRuns(open(t))
	require.Equal(t, io.EOF, err)
	require.Len(t, want, 3)

	// Each case has the number of samples read before the seeks, in groups of every channel. It then has the number of
	// changes among them.
	for name, tt := range map[string]struct{ groups, changes int }{
		"before the change":   {6 * size, 0},
		"at the new format":   {6 * size, 1},
		"in the new format":   {6*size + 100, 1},
		"in the third format": {11*size + 10, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker := open(t)
			require.NoError(t, readOn(walker, tt.groups, tt.changes))

			// The rest is that of a walker that goes on without a seek.
			other := open(t)
			require.NoError(t, readOn(other, tt.groups, tt.changes))

			index := walker.Index()
			rest, failure := playRuns(other)
			require.Equal(t, io.EOF, failure)

			require.ErrorIs(t, cancelSeek(t.Context(), walker), context.Canceled)
			assert.Equal(t, index, walker.Index())

			runs, failure := playRuns(walker)
			require.Equal(t, io.EOF, failure)
			assert.Equal(t, rest, runs)
			assert.Equal(t, want[tt.changes+1:], runs[1:])

			for _, sample := range []int64{100, 0, 6 * size} {
				require.NoError(t, seek(t.Context(), walker, sample))
				assert.Equal(t, sample, walker.Index())

				first := want[0]
				first.start = sample

				// A run without samples has nil.
				first.samples = append([]int32(nil), first.samples[2*sample:]...)

				again, failure := playRuns(walker)
				require.Equal(t, io.EOF, failure)
				assert.Equal(t, append([]run{first}, want[1:]...), again)
			}
		})
	}
}

// TestFormatChangeInside checks seeks from a frame of another format between those of a long stream. The length goes up
// to the last frame of the file, and the number of that frame says nothing of the place in the stream.
func TestFormatChangeInside(t *testing.T) {
	t.Parallel()

	const (
		size   = 80
		frames = 400
		before = 200
	)

	made := flactest.FixedRecording(81, 2, frames, size)

	for name, number := range map[string]uint64{"a low number": 3, "a high number": 390} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			other := flactest.Noise(82, 1, size, 16).Frame(number)

			for _, sample := range []int64{0, 10 * size, 190 * size, 395 * size} {
				walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(made.Part(0, before), other, made.From(before))))
				require.NoError(t, err)
				require.NoError(t, readOn(walker, before*size+1, 1))
				require.NoError(t, seek(t.Context(), walker, sample))
				require.Equal(t, sample, walker.Index())

				got := make([]int32, 2*size)

				_, err = walker.Read(got)
				require.NoError(t, err)
				assert.Equal(t, made.Samples[2*sample:2*(sample+size)], got, "seek to %d", sample)
			}
		})
	}
}
