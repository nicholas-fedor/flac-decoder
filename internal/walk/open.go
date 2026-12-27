// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"context"
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/internal/source"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// ErrNoStream means that a reader holds no FLAC stream.
var ErrNoStream = errors.New("no FLAC stream")

// Rewind goes to the first frame.
//
// A stream with STREAMINFO starts at sample 0, so a first frame with a higher index shows a gap. A
// gap too long to fill with silence shows a stream that was joined midway instead.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//
// Returns:
//   - error: a read or seek error, or the context's error.
func (w *Walker) Rewind(ctx context.Context) error {
	var none Stats

	w.Stats = none
	w.Position.Start.Sample = timeline.Unknown

	if w.Described() {
		w.Position.Start.Sample = 0
	}

	w.MoveTo(w.Position.Start)

	err := w.advance(ctx, -1)

	w.first = w.current

	if err != nil || w.Block.Left() == 0 {
		return err
	}

	if w.Index() > 0 {
		w.Block.Silence, w.Stats.Silenced = 0, 0
	}

	w.Position.Start.Sample = w.Index()

	return nil
}

// Start reads the metadata and decodes the first whole frame. A marker before that frame starts the
// metadata again.
//
// Parameters:
//   - ctx: cancels the search for the frame.
//   - src: the stream.
//
// Returns:
//   - error: [ErrNoStream], a read error, the context's error, or [io.ErrUnexpectedEOF] when the
//     stream ends inside its metadata and no frame is found.
func (w *Walker) Start(ctx context.Context, src *source.Source) error {
	w.Source = src

	var damage, err error

	for more := true; more; more = errors.Is(w.end, source.ErrMarker) {
		damage = w.readMetadata()
		if errors.Is(damage, source.ErrRead) {
			return damage
		}

		err = w.Rewind(ctx)
	}

	w.Source.Release()

	switch {
	case err != nil || w.Block.Left() > 0:
		return err
	case errors.Is(damage, io.ErrUnexpectedEOF):
		return damage
	case !w.Described():
		return ErrNoStream
	default:
	}

	w.info = Info{
		SampleRate: w.streamInfo.SampleRate,
		Channels:   w.streamInfo.Channels,
		BitDepth:   w.streamInfo.BitDepth,
	}

	return nil
}
