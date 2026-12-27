// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// outcome is what a stream decodes to.
type outcome struct {
	// end is the error that ended the walk.
	end error
	// samples holds the samples.
	samples []int32
	// info is the format.
	info Info
	// stats counts the frames and the damage.
	stats Stats
	// length is the index of the sample after the last frame in the file, or 0.
	length int64
}

// place returns where a frame of a native stream without metadata starts. Each one has the same number of samples.
func place(made *flactest.Recording, number, size int) timeline.Place {
	offset := int64(len(made.Part(0, number)))

	return timeline.Place{Offset: offset, Sample: int64(number * size), Stream: offset}
}

// play decodes a stream from where the walker stands.
func play(walker *Walker) outcome {
	samples, end := flactest.ReadAll(walker.Read, 1000*walker.Info().Channels)

	return outcome{
		end: end, samples: samples, info: walker.Info(), stats: walker.Stats, length: walker.Position.Limit.Sample,
	}
}

// seek moves to a sample, or leaves the walker where it stood.
func seek(ctx context.Context, walker *Walker, sample int64) error {
	return walker.Try(func() error {
		_, err := walker.Locate(ctx, sample)

		return err
	})
}

// startBoth starts a stream that comes in pieces, as from a network, and a file with the same bytes.
func startBoth(t *testing.T, stream []byte) []*Walker {
	t.Helper()

	pieces := &flactest.HiccupFile{Reader: bytes.NewReader(stream), Left: 0, Size: flactest.ReadSize / 2}

	streamed, err := startStream(t.Context(), pieces)
	require.NoError(t, err)

	file, err := startFile(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	return []*Walker{streamed, file}
}

// startFile starts a file whose stream goes on up to its last frame.
func startFile(ctx context.Context, src io.ReadSeeker) (*Walker, error) {
	file, err := source.NewFile(ctx, src)
	if err != nil {
		return nil, err
	}

	walker := new(Walker)

	err = walker.Start(ctx, file)
	if err != nil {
		return nil, err
	}

	walker.Source.Confine(walker.First())

	err = walker.FindLast(ctx)
	if err != nil {
		return nil, err
	}

	walker.Source.Release()

	err = walker.Rewind(ctx)
	if err != nil {
		return nil, err
	}

	walker.Position.Keep()

	return walker, nil
}

// startStream starts a stream that cannot seek.
func startStream(ctx context.Context, src io.Reader) (*Walker, error) {
	walker := new(Walker)

	err := walker.Start(ctx, source.New(ctx, src))
	if err != nil {
		return nil, err
	}

	return walker, nil
}
