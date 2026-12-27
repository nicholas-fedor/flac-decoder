// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// Sizes of the files that the tests seek in.
const (
	// seekFrames is the number of frames.
	seekFrames = 300
	// seekBlock is the number of samples in a frame.
	seekBlock = 500
)

// TestSeekErrors checks which seeks a decoder refuses.
func TestSeekErrors(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(43, 2, 3, 80)

	decoder, err := OpenStream(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)
	require.Equal(t, ErrNotSeekable, decoder.Seek(t.Context(), 0))

	decoder, err = Open(t.Context(), bytes.NewReader(made.From(0)))
	require.NoError(t, err)

	for _, sample := range []int64{-1, 241, math.MaxInt64} {
		require.ErrorIs(t, decoder.Seek(t.Context(), sample), ErrOutOfRange)
	}

	got, err := flactest.ReadAll(decoder.Read, 64)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, made.Samples, got)
}

// TestSeekOn checks that a short seek forward goes on from the current frame without a move in the file, and
// that one to the length stops before another stream.
func TestSeekOn(t *testing.T) {
	t.Parallel()

	first, second := flactest.FixedRecording(42, 2, 20, seekBlock), flactest.FixedRecording(43, 2, 20, seekBlock)
	file := &flactest.BrittleFile{Reader: bytes.NewReader(append(first.From(0), second.From(0)...)), Reads: 99, Seeks: 99}

	decoder, err := Open(t.Context(), file)
	require.NoError(t, err)
	require.NoError(t, decoder.Seek(t.Context(), 5*seekBlock))

	file.Seeks = 0

	require.NoError(t, decoder.Seek(t.Context(), 8*seekBlock-1))

	samples := make([]int32, 2)

	_, err = decoder.Read(samples)
	require.NoError(t, err)
	assert.Equal(t, first.Samples[2*(8*seekBlock-1):2*8*seekBlock], samples)

	file.Seeks = 99

	require.NoError(t, decoder.Seek(t.Context(), 20*seekBlock-1))
	require.NoError(t, decoder.Seek(t.Context(), 20*seekBlock))

	_, err = decoder.Read(samples)
	require.NoError(t, err)
	assert.Equal(t, second.Samples[:2], samples)
}

// TestSeekWrongNumbers checks that seeks end in a file whose numbers do not go up.
func TestSeekWrongNumbers(t *testing.T) {
	t.Parallel()

	for name, number := range map[string]func(at uint64) uint64{
		"every number the same": func(uint64) uint64 { return 0 },
		"going down":            func(at uint64) uint64 { return seekFrames - at },
		"in no order":           func(at uint64) uint64 { return at * 7919 % seekFrames },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := make([]byte, 0, 2*2*seekFrames*(seekBlock+10))
			for at := range uint64(seekFrames) {
				file = append(file, flactest.Noise(at, 2, seekBlock, 16).Frame(number(at))...)
			}

			decoder, err := Open(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			length, _ := decoder.Len()

			for sample := int64(0); sample <= length; sample += 1 + length/50 {
				require.NoError(t, decoder.Seek(t.Context(), sample))

				_, err = decoder.Read(make([]int32, 1000))
				require.True(t, err == nil || err == io.EOF, "%v", err) //nolint:errorlint // Read gives it unwrapped.
			}
		})
	}
}
