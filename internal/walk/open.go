// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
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
// The stream starts with silence when damage has destroyed its first frames. Otherwise it starts at the first whole
// frame, whatever the index of that is.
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

	w.Position.Begin(w.Index())

	return nil
}

// Start reads the metadata and decodes the first whole frame. Where another stream starts before that frame, it reads
// the metadata of that one instead.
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

	for more := true; more; {
		damage = w.readMetadata()

		switch {
		case errors.Is(damage, source.ErrMarker):
			continue
		case errors.Is(damage, source.ErrRead):
			return damage
		default:
		}

		err = w.Rewind(ctx)
		more = errors.Is(w.end, source.ErrMarker)
	}

	w.Source.Release(0)

	switch {
	case err != nil || w.Block.Left() > 0:
		return err
	case errors.Is(damage, io.ErrUnexpectedEOF):
		return damage
	case !w.Described():
		return ErrNoStream
	default:
	}

	w.info = w.stated()

	return nil
}
