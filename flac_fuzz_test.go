// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// Limits of what the fuzz targets do with one input.
const (
	// maxBytewise is the size of the largest stream that is also read one byte at a time.
	maxBytewise = 1 << 12
	// maxGroups is the most samples of each channel that a seek is compared over.
	maxGroups = 1 << 12
)

// FuzzRead checks that any stream decodes to its end in whole groups of samples within the bit
// depth, and to the same samples when it comes one byte at a time.
//
// The seed corpus holds the fixtures and small streams with stereo, junk, damage, a change of format and pages of
// Ogg.
func FuzzRead(f *testing.F) {
	for _, data := range fixtures(f) {
		f.Add(data)
	}

	first, second := flactest.Noise(1, 2, 20, 16), flactest.Noise(2, 2, 30, 16)

	f.Add(slices.Concat(flactest.VariableInfo(44100, 2, 16), first.Stored(flactest.LeftSide).Frame(0),
		second.Stored(flactest.SideRight).Frame(1), first.Stored(flactest.MidSide).Frame(2)))
	f.Add(slices.Concat(first.Frame(0), []byte("\xff\xf8junk"), second.Frame(1)[:50], first.Frame(2)))
	f.Add(slices.Concat(first.Frame(0), flactest.Noise(3, 1, 20, 24).Frame(1)))
	f.Add(slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.VariableInfo(44100, 2, 16), first.Frame(0), second.Frame(1))...))

	f.Fuzz(func(t *testing.T, stream []byte) {
		decoder, err := OpenStream(t.Context(), bytes.NewReader(stream))
		if err != nil {
			require.Nil(t, decoder)

			return
		}

		info := decoder.Info()
		require.Positive(t, info.Channels)

		samples, end := flactest.ReadAll(decoder.Read, 4096*info.Channels)
		require.True(t, errors.Is(end, io.EOF) || errors.Is(end, io.ErrUnexpectedEOF), "%v", end)
		assert.Zero(t, len(samples)%info.Channels)

		limit := int64(1) << (info.BitDepth - 1)
		for _, sample := range samples {
			require.True(t, int64(sample) >= -limit && int64(sample) < limit, "%d at %d bits", sample, info.BitDepth)
		}

		if len(stream) > maxBytewise {
			return
		}

		decoder, err = OpenStream(t.Context(), iotest.OneByteReader(bytes.NewReader(stream)))
		require.NoError(t, err)
		assert.Equal(t, info, decoder.Info())

		again, endAgain := flactest.ReadAll(decoder.Read, info.Channels)
		assert.Equal(t, end, endAgain)
		assert.Equal(t, samples, again)
	})
}

// FuzzSeek checks that any file opens or fails, and that every seek within its length ends. In a file
// where each sample has one place, a seek gives what is left of a decode from the start.
//
// The seed corpus holds the fixtures and small files with a seek table, damage, a gap, a cut and pages of Ogg.
func FuzzSeek(f *testing.F) {
	for _, data := range fixtures(f) {
		f.Add(data, uint32(1000))
	}

	made := flactest.FixedRecording(50, 2, 8, 20)
	point := flactest.SeekPoint{Sample: 40, Offset: uint64(2 * len(made.Frames[0])), BlockSize: 20}

	f.Add(append(flactest.FixedInfo(500, 0, flactest.SeekTable(point)), made.From(0)...), uint32(70))
	f.Add(slices.Concat(flactest.FixedInfo(20, 200), made.Frames[0], flactest.Damaged(made.Frames[1]), made.From(4)), uint32(50))
	f.Add(slices.Concat(flactest.VariableInfo(44100, 2, 16), made.From(1)[:300]), uint32(30))
	f.Add(slices.Concat(append(
		flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(20, 0), made.Frames[:5]...), flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(20, 0), made.Frames...)...,
	)...), uint32(70))

	f.Fuzz(func(t *testing.T, data []byte, place uint32) {
		decoder, err := Open(t.Context(), bytes.NewReader(data))
		if err != nil {
			require.Nil(t, decoder)

			return
		}

		length, known := decoder.Len()
		require.True(t, known)
		require.GreaterOrEqual(t, length, int64(0))

		indexes, samples, err := flactest.ReadGroups(decoder.Read, decoder.Position, decoder.Info().Channels, maxGroups)
		require.True(t, err == nil || decoder.walk.End() != nil, "%v", err)

		target := int64(place) % (length + 1)

		require.NoError(t, decoder.Seek(t.Context(), target))
		require.GreaterOrEqual(t, decoder.Position(), int64(0))

		next, _ := slices.BinarySearch(indexes, target)

		// A seek point can lead to a frame inside the audio of another one.
		if next == len(indexes) || hasSeekTable(data) {
			return
		}

		channels := decoder.Info().Channels
		want := samples[next*channels:]
		got := make([]int32, len(want))

		read, err := decoder.Read(got)
		require.True(t, err == nil || decoder.walk.End() != nil, "%v", err)

		// A seek can find any of the places that a sample has.
		if !slices.Equal(want, got[:read]) && !ambiguous(t, data) {
			assert.Equal(t, want, got[:read])
		}
	})
}

// ambiguous reports whether a sample can have more than one place in a file.
//
// That is so when the index falls or a block runs into the samples of the next frame. It can also be so when the file
// goes on where Read ends.
//
// Parameters:
//   - t: the test, which fails when the file does not open.
//   - data: the contents of the file.
//
// Returns:
//   - bool: whether a sample can.
func ambiguous(t *testing.T, data []byte) bool {
	t.Helper()

	decoder, err := Open(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	for group := make([]int32, decoder.Info().Channels); ; {
		// The index can only jump between blocks, so the first sample of each block shows every fall.
		decoder.walk.Block.Skip(decoder.walk.Block.Left())

		end, stands := decoder.Position(), &decoder.walk.Position

		// When the next frame is damaged, a seek can find its silence, but Read gives the long block.
		if stands.Step.Bound(stands.Last) < stands.Step.After(stands.Last) {
			return true
		}

		_, err = decoder.Read(group)
		if err != nil {
			// Open can miss a frame of another format, where Read ends. A seek can then find the frames after it.
			return decoder.walk.Past().Offset < stands.Limit.Offset
		}

		if decoder.Position() <= end {
			return true
		}
	}
}

// fixtures returns the contents of every audio file in testdata.
func fixtures(f *testing.F) [][]byte {
	f.Helper()

	var files [][]byte

	for _, pattern := range []string{"testdata/*.flac", "testdata/*.oga"} {
		names, err := filepath.Glob(pattern)
		require.NoError(f, err)
		require.NotEmpty(f, names)

		for _, name := range names {
			data, err := os.ReadFile(name)
			require.NoError(f, err)

			files = append(files, data)
		}
	}

	return files
}

// hasSeekTable reports whether the metadata after any marker in a file has a seek table.
func hasSeekTable(data []byte) bool {
	for {
		start := bytes.Index(data, []byte(flactest.Marker))
		if start < 0 {
			return false
		}

		// Damaged metadata can have one too.
		blocks, _ := metadata.Read(bytes.NewReader(data[start:]), metadata.TypeSeekTable)
		if blocks.SeekTable != nil {
			return true
		}

		data = data[start+1:]
	}
}
