// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// endingContext is a context that is canceled after some checks.
type endingContext struct {
	context.Context //nolint:containedctx // It stands in for the context.

	// checks is the number of checks until it is canceled.
	checks int
}

// outcome is what a stream decodes to.
type outcome struct {
	// end is the error that ended the decode.
	end error
	// samples holds the samples.
	samples []int32
	// info is the format.
	info Info
	// stats counts the frames and the damage.
	stats Stats
	// length is the length that the decoder gives, or 0.
	length int64
}

// Err counts the checks.
func (c *endingContext) Err() error {
	c.checks--
	if c.checks < 0 {
		return context.Canceled
	}

	return nil
}

// openBoth opens a stream once with OpenStream, which gets it in pieces as from a network, and once with Open.
func openBoth(t *testing.T, stream []byte) []*Decoder {
	t.Helper()

	pieces := &flactest.HiccupFile{Reader: bytes.NewReader(stream), Left: 0, Size: flactest.ReadSize / 2}

	streamed, err := OpenStream(t.Context(), pieces)
	require.NoError(t, err)

	file, err := Open(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	return []*Decoder{streamed, file}
}

// play decodes a stream from where the decoder is.
func play(decoder *Decoder) outcome {
	samples, end := flactest.ReadAll(decoder.Read, 1000*decoder.Info().Channels)
	length, _ := decoder.Len()

	return outcome{end: end, samples: samples, info: decoder.Info(), stats: decoder.Stats(), length: length}
}

// numbered returns the header of a frame.
func numbered(number int64, blockSize int, variable bool) frame.Header {
	return frame.Header{
		Number: number, SampleRate: 44100, BlockSize: blockSize, Channels: 2, BitDepth: 16, Size: 8,
		Decorrelation: frame.Independent, Variable: variable,
	}
}
