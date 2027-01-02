// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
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

	// start is the metadata of the later stream, and want is the place in it where the search goes on.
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

	// data is what the file holds of the metadata.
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

	// end is where the first stream ends, and want is where the search goes on.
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

// TestFollowFailure checks that a read error inside the metadata of a later stream comes once and loses no frame. The
// next search follows the blocks again.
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

			require.Equal(t, int64(len(start)), input.Place().Offset)
		})
	}
}

// TestFollowEmpty checks streams without audio before a later one that has some. The STREAMINFO of the last one counts,
// also when damage or other bytes hide where the metadata before it ends. The marker of data inside the metadata does
// not count, unless its own metadata leads to a frame.
func TestFollowEmpty(t *testing.T) {
	t.Parallel()

	frame := flactest.Noise(1, 2, 80, 16).Frame(0)
	empty := flactest.FixedInfo(80, 7, application([]byte("some data")))
	start := flactest.FixedInfo(80, 8, application([]byte("some data")))
	outer := flactest.FixedInfo(80, 8, application(flactest.FixedInfo(80, 9), []byte("other")))

	// before holds the streams without audio, and start is the metadata of the stream after them.
	for name, tt := range map[string]struct {
		before []byte
		start  []byte
	}{
		"one":                    {empty, start},
		"three":                  {bytes.Repeat(empty, 3), start},
		"a cut one":              {empty[:50], start},
		"two cut ones":           {slices.Concat(empty[:50], empty[:60]), start},
		"other bytes":            {append(slices.Clone(empty), "other"...), start},
		"a marker inside":        {empty, outer},
		"a marker after cut one": {empty[:50], outer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(tt.before, tt.start, frame)

			for _, stream := range []io.Reader{bytes.NewReader(data), iotest.OneByteReader(bytes.NewReader(data))} {
				input := newSource(stream)
				input.FoundFrame()

				_, err := input.FindHeader(t.Context(), NoLimit)
				require.NoError(t, err)
				assert.Equal(t, int64(len(tt.before)+len(tt.start)), input.Place().Offset)
				assert.Equal(t, int64(8), input.Declared().Samples)
			}
		})
	}
}

// TestFollowEmptyFailure checks that a read error anywhere in a stream without audio, or in the one after it, comes once
// and changes nothing.
func TestFollowEmptyFailure(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(80, 7, application([]byte("some data")))[:50]
	start := flactest.FixedInfo(80, 8, application([]byte("some data")))
	data := slices.Concat(head, start, flactest.Noise(1, 2, 80, 16).Frame(0))

	for cut := 1; cut < len(head)+len(start)+4; cut++ {
		input := newSource(&flactest.Steps{{Data: data[:cut]}, {Err: flactest.ErrBroken}, {Data: data[cut:]}})
		input.FoundFrame()

		_, err := input.FindHeader(t.Context(), NoLimit)
		require.ErrorIs(t, err, flactest.ErrBroken, "after %d bytes", cut)

		_, err = input.FindHeader(t.Context(), NoLimit)
		require.NoError(t, err, "after %d bytes", cut)
		assert.Equal(t, int64(len(head)+len(start)), input.Place().Offset, "after %d bytes", cut)
		assert.Equal(t, int64(8), input.Declared().Samples, "after %d bytes", cut)
	}
}

// TestFollowMany checks that a search follows markers again further on in the file, once the markers before them that lead
// nowhere have used up the limit. That goes for a search before the first frame and for one after a frame.
func TestFollowMany(t *testing.T) {
	t.Parallel()

	head, next := flactest.FixedInfo(80, 7), flactest.FixedInfo(80, 8)
	inner := append(flactest.FixedInfo(80, 9), "other"...)
	strays := slices.Concat(head[:40], bytes.Repeat(inner, maxStrays))

	for _, size := range []int{1000, 2*strayShare + 1000} {
		for _, later := range []bool{false, true} {
			input := newSource(bytes.NewReader(slices.Concat(
				strays, make([]byte, size), next, flactest.Noise(1, 2, 80, 16).Frame(0),
			)))

			if later {
				input.FoundFrame()
			} else {
				input.opened = int64(len(flactest.Marker))
			}

			input.markers = NoLimit

			_, err := input.FindHeader(t.Context(), NoLimit)
			follows := size > strayShare

			if follows && !later {
				require.ErrorIs(t, err, ErrMarker)
				assert.Equal(t, int64(len(strays)+size), input.Place().Offset)

				continue
			}

			require.NoError(t, err)
			assert.Equal(t, follows, input.Declared().Samples == 8)
		}
	}
}

// TestFollowStopped checks that a search goes through a chain of streams without audio only up to the offset where the
// source stops, or up to a count of the work.
func TestFollowStopped(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(80, 7)
	size := int64(len(info))

	// limits holds the offset and the count of the work at which the source stops.
	for name, limits := range map[string][2]int64{"an offset": {10 * size, NoLimit}, "work": {NoLimit, 10 * size}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(bytes.NewReader(bytes.Repeat(info, 5000)))
			input.markers = NoLimit
			input.FoundFrame()
			input.StopAt(limits[0], limits[1])

			_, err := input.FindHeader(t.Context(), NoLimit)
			require.Equal(t, io.EOF, err)
			assert.LessOrEqual(t, input.offset, 11*size+readSize)
		})
	}
}
