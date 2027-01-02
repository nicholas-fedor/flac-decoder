// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenStreamCanceled checks that OpenStream stops when its context ends inside metadata that goes on for ever.
func TestOpenStreamCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	reads := 0

	_, err := OpenStream(ctx, io.MultiReader(bytes.NewReader(flactest.VariableInfo(44100, 2, 16)[:4]), flactest.ReaderFunc(func(buffer []byte) (int, error) {
		reads++

		if reads == 10 {
			cancel()
		}

		// Each block is one of padding with no bytes.
		return copy(buffer, "\x01\x00\x00\x00"), nil
	})))

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 10, reads)
}

// TestReadAfterOpen checks that the context of Open and OpenStream has no effect on a later Read or Seek.
func TestReadAfterOpen(t *testing.T) {
	t.Parallel()

	head, made := flactest.FixedInfo(4096, 0), flactest.FixedRecording(222, 2, 40, 4096)
	pages := flactest.OggStream{Segments: 100, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	// Each case has the same stream in another container.
	for name, file := range map[string][]byte{"native": append(head, made.From(0)...), "ogg": slices.Concat(pages...)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())

			decoder, err := Open(ctx, bytes.NewReader(file))
			require.NoError(t, err)

			stream, err := OpenStream(ctx, bytes.NewReader(file))
			require.NoError(t, err)
			cancel()

			require.ErrorIs(t, decoder.Seek(ctx, 100_000), context.Canceled)

			for _, opened := range []*Decoder{decoder, stream} {
				got, end := flactest.ReadAll(opened.Read, 1000)
				assert.Equal(t, io.EOF, end)
				assert.True(t, slices.Equal(made.Samples, got))
			}
		})
	}
}

// TestOggCanceled checks that Open and OpenStream stop when their context ends, although only pages of another stream
// follow. That is so without a FLAC stream, inside the metadata, inside a frame and after the last one.
func TestOggCanceled(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: []byte{0}})
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, flactest.FixedRecording(221, 2, 4, 80).Frames...)
	whole := slices.Concat(pages...)
	video := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025)), 100)

	// start is what comes before the pages of the other stream.
	for name, start := range map[string][]byte{
		"no FLAC stream": nil, "metadata": pages[0], "frame": whole[:len(whole)-20], "end": whole,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, seeks := range []bool{false, true} {
				ctx, cancel := context.WithCancel(t.Context())
				file := bytes.NewReader(slices.Concat(flactest.OggDecoy(flactest.OggFirst), start, video))
				reads := 0

				read := flactest.ReaderFunc(func(buffer []byte) (int, error) {
					reads++

					if reads == 10 {
						cancel()
					}

					return file.Read(buffer)
				})

				var err error
				if seeks {
					_, err = Open(ctx, struct {
						io.Reader
						io.Seeker
					}{read, file})
				} else {
					_, err = OpenStream(ctx, read)
				}

				cancel()

				// OpenStream needs no more than the first frame.
				if !seeks && (name == "frame" || name == "end") {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, context.Canceled)
				}

				assert.LessOrEqual(t, reads, 10)
			}
		})
	}
}
