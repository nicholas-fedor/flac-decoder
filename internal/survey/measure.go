// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// explorer moves a walker through a file to find out which frames are the stream's own.
type explorer struct {
	// walk is the walker.
	walk *walk.Walker
}

// Measure finds the end of the stream that the file starts with, and goes back to its start. Every later search keeps
// to what it finds.
//
// Parameters:
//   - ctx: cancels the search for the last frame.
//   - walker: the walker, which has just started the file. It then stands at the first sample again.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func Measure(ctx context.Context, walker *walk.Walker) error {
	header := walker.Position.Last

	err := walker.FindLast(ctx)
	if err != nil {
		return err
	}

	// The marker of another stream can be all that damage has left of its start. It proves nothing when the length in
	// STREAMINFO ends at the last frame, or when the stream has no STREAMINFO to tell a copy by.
	if walker.Described() && !walker.Position.Complete() {
		walker.Source.StopAtMarkers(walker.First())
	}

	// The first frame alone did not show what its number counts, but the ones since then can have.
	first := timeline.Frame{
		Offset: walker.First(), Sample: walker.Position.Step.First(header), Stream: 0,
		Header: header,
	}

	found, err := explorer{walk: walker}.trim(ctx, first, walker.Current())
	if err != nil {
		return err
	}

	// Frames before the end count toward the length, wherever they lie. A seek and Read have to give them too.
	walker.Source.Release(walker.Position.Limit.Offset)

	err = walker.Rewind(ctx)
	if err != nil {
		return err
	}

	// Another stream can change what the numbers count while it plays. A seek goes back to what they count now.
	walker.Position.Keep()

	walker.Parts = found.parts(walker.Position.Scope)

	return nil
}
