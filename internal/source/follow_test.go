// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
)

// application returns an application block.
//
// Parameters:
//   - data: what the application has stored in it.
//
// Returns:
//   - flactest.Block: the block.
func application(data ...[]byte) flactest.Block {
	return flactest.Block{Type: flactest.TypeApplication, Body: append([]byte("test"), slices.Concat(data...)...), Last: false}
}

// TestFollow checks where a search goes on after the marker of a later stream. That is the frame right after its
// metadata, or the first header in the metadata when damage hides the way there.
func TestFollow(t *testing.T) {
	t.Parallel()

	frame, inner := flactest.Noise(1, 2, 80, 16).Frame(0), flactest.Noise(2, 1, 80, 16).Frame(5)

	valid := flactest.FixedInfo(80, 8, application(inner, inner), flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 9), Last: false})
	inside := bytes.Index(valid, inner)

	// The size of the application block is right before its body.
	resized := func(change int) []byte {
		made := slices.Clone(valid)
		made[inside-5] = byte(int(made[inside-5]) + change)

		return made
	}

	large := flactest.FixedInfo(80, 8, application(inner, make([]byte, maxAhead-1000)))
	huge := flactest.FixedInfo(80, 8, application(inner, make([]byte, maxAhead)))
	many := flactest.FixedInfo(80, 8, append([]flactest.Block{application(inner)}, make([]flactest.Block, maxFollowed)...)...)

	// A stream that gives one byte at a time needs four of its reads for each block header.
	slow := flactest.FixedInfo(80, 8, append([]flactest.Block{application(inner)},
		slices.Repeat([]flactest.Block{{Type: flactest.TypePadding, Body: make([]byte, 9), Last: false}}, 100)...)...)

	for name, tt := range map[string]struct {
		start []byte
		want  int
	}{
		"frames in a block":        {valid, len(valid)},
		"a large block":            {large, len(large)},
		"a hundred blocks":         {slow, len(slow)},
		"a block above 1 MiB":      {huge, bytes.Index(huge, inner)},
		"a size that is too large": {resized(1), inside},
		"a size that is too small": {resized(-1), inside},
		"hundreds of blocks":       {many, bytes.Index(many, inner)},
		"other bytes at its end":   {append(slices.Clone(valid), 0), inside},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat([]byte("junk"), tt.start, frame)

			for _, stream := range []io.Reader{
				bytes.NewReader(data), iotest.HalfReader(bytes.NewReader(data)), iotest.OneByteReader(bytes.NewReader(data)),
			} {
				input := newSource(stream)
				input.FoundFrame()

				_, err := input.FindHeader(t.Context(), NoLimit)
				require.NoError(t, err)
				assert.Equal(t, int64(len("junk")+tt.want), input.Place().Offset)
				assert.Equal(t, int64(8), input.Declared().Samples)
			}
		})
	}
}

// TestFollowEnd checks that a stream which ends inside its metadata, or right after it, still gives the frames that a
// search finds there.
func TestFollowEnd(t *testing.T) {
	t.Parallel()

	inner := flactest.Noise(2, 1, 80, 16).Frame(5)
	start := flactest.FixedInfo(80, 8, application(inner, []byte("rest")))

	for name, data := range map[string][]byte{"inside": start[:len(start)-1], "right after": start} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(bytes.NewReader(data))
			input.FoundFrame()

			_, err := input.FindHeader(t.Context(), NoLimit)
			require.NoError(t, err)
			assert.Equal(t, int64(bytes.Index(data, inner)), input.Place().Offset)
			assert.Equal(t, int64(8), input.Declared().Samples)
		})
	}
}

// TestFollowWait checks that a wrong size far above 1 MiB does not make a live stream wait. The search gives the next
// frame without another read.
func TestFollowWait(t *testing.T) {
	t.Parallel()

	start := flactest.FixedInfo(80, 8, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 100), Last: false})
	start[len(start)-103] = 0x7f

	data := append(slices.Clone(start), flactest.Noise(1, 2, 80, 16).Frame(0)...)

	input := newSource(io.MultiReader(bytes.NewReader(data), iotest.ErrReader(flactest.ErrBroken)))
	input.FoundFrame()

	_, err := input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)
	assert.Equal(t, int64(len(start)), input.Place().Offset)
}

// TestFollowScope checks that only the metadata after the end of the stream that the file starts with is followed. While
// a source is confined, none is.
func TestFollowScope(t *testing.T) {
	t.Parallel()

	inner := flactest.Noise(2, 1, 80, 16).Frame(5)
	start := flactest.FixedInfo(80, 8, application(inner))
	data := slices.Concat([]byte("junk"), start, flactest.Noise(1, 2, 80, 16).Frame(0))
	hidden, after := int64(bytes.Index(data, inner)), int64(len("junk")+len(start))

	for name, tt := range map[string]struct {
		end      int64
		confined bool
		want     int64
	}{
		"right after the end": {4, false, after},
		"before the end":      {5, false, hidden},
		"confined":            {0, true, hidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(bytes.NewReader(data))
			input.Release(tt.end)

			if tt.confined {
				input.Confine(0)
			}

			input.FoundFrame()

			_, err := input.FindHeader(t.Context(), NoLimit)
			require.NoError(t, err)
			assert.Equal(t, tt.want, input.Place().Offset)
			assert.Equal(t, int64(8), input.Declared().Samples)
		})
	}
}

// TestFollowFailure checks that a read error inside the metadata of a later stream comes once and loses no frame. Before
// the end of STREAMINFO, the next search follows the blocks. After it, the search goes over the bytes that it has.
func TestFollowFailure(t *testing.T) {
	t.Parallel()

	frame, inner := flactest.Noise(1, 2, 80, 16).Frame(0), flactest.Noise(2, 1, 80, 16).Frame(5)
	start := flactest.FixedInfo(80, 8, application(inner))
	data := append(slices.Clone(start), frame...)

	for cut := 1; cut < len(start)+4; cut++ {
		t.Run(fmt.Sprintf("error after %d bytes", cut), func(t *testing.T) {
			t.Parallel()

			input := newSource(&flactest.Steps{{Data: data[:cut]}, {Err: flactest.ErrBroken}, {Data: data[cut:]}})
			input.FoundFrame()

			_, err := input.FindHeader(t.Context(), NoLimit)
			require.ErrorIs(t, err, flactest.ErrBroken)

			_, err = input.FindHeader(t.Context(), NoLimit)
			require.NoError(t, err)
			require.Equal(t, int64(8), input.Declared().Samples)

			want := len(start)
			if cut >= ogg.StartSize {
				want = bytes.Index(data, inner)
			}

			require.Equal(t, int64(want), input.Place().Offset)
		})
	}
}
