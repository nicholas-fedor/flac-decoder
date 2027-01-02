// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestFoundMarker checks where a search for the first frame stops once the marker of the stream has been read. That is
// at a later marker whose metadata leads to a frame or to another stream. The marker of data inside damaged metadata
// does not stop it. Neither does any marker after a frame or once the stream has been opened.
func TestFoundMarker(t *testing.T) {
	t.Parallel()

	frame := flactest.Noise(1, 2, 80, 16).Frame(0)
	head, next := flactest.FixedInfo(80, 7), flactest.FixedInfo(80, 8)
	inner := append(flactest.FixedInfo(80, 9), "other"...)

	// end tells the source that a frame has come or that the stream is open. want is where the search stops, or -1 when
	// it finds the frame.
	for name, tt := range map[string]struct {
		data []byte
		end  func(input *Source)
		want int
	}{
		"before a frame":        {slices.Concat(head, inner, next, frame), nil, len(head) + len(inner)},
		"before another stream": {slices.Concat(head, inner, next, next), nil, len(head) + len(inner)},
		"before other bytes":    {slices.Concat(head, inner, frame), nil, -1},
		"after a frame":         {slices.Concat(head, next, frame), (*Source).FoundFrame, -1},
		"after the opening":     {slices.Concat(head, next, frame), func(input *Source) { input.Release(0) }, -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, stream := range []io.Reader{bytes.NewReader(tt.data), iotest.OneByteReader(bytes.NewReader(tt.data))} {
				input := newSource(stream)

				_, err := metadata.Read(input)
				require.NoError(t, err)

				input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})

				if tt.end != nil {
					tt.end(input)
				}

				_, err = input.FindHeader(t.Context(), NoLimit)

				if tt.want < 0 {
					require.NoError(t, err)

					continue
				}

				require.ErrorIs(t, err, ErrMarker)
				assert.Equal(t, int64(tt.want), input.Place().Offset)
			}
		})
	}
}

// TestFoundMarkerMany checks that a source follows only so many markers that lead nowhere. After them, it goes past the
// marker of a stream too, before the first frame and after one. Each one counts once, however often a search meets it.
// Every MiB of the file allows one more, and only those before a place count for it.
func TestFoundMarkerMany(t *testing.T) {
	t.Parallel()

	head, next := flactest.FixedInfo(80, 7), flactest.FixedInfo(80, 8)
	inner := append(flactest.FixedInfo(80, 9), "other"...)

	for _, later := range []bool{false, true} {
		for count, stops := range map[int]bool{maxStrays - 2: true, maxStrays: false} {
			data := slices.Concat(head[:40], bytes.Repeat(inner, count), next, flactest.Noise(1, 2, 80, 16).Frame(0))
			input := newSource(bytes.NewReader(data))

			if later {
				input.FoundFrame()
			} else {
				_, err := io.ReadFull(input, make([]byte, len(flactest.Marker)))
				require.NoError(t, err)

				input.FoundMarker()
				input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})
			}

			_, err := input.FindHeader(t.Context(), NoLimit)

			if stops && !later {
				require.ErrorIs(t, err, ErrMarker, "%d markers", count)
				assert.Equal(t, int64(40+count*len(inner)), input.Place().Offset)

				continue
			}

			require.NoError(t, err)
			assert.Equal(t, int64(40+count*len(inner)+len(next)), input.Place().Offset)
			assert.Equal(t, later && stops, input.Declared().Samples == 8, "%d markers", count)
		}
	}

	input := newSource(bytes.NewReader(slices.Concat(inner, inner)))

	for range 2 * maxStrays {
		input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})
		input.FoundFrame()

		_, err := input.FindHeader(t.Context(), NoLimit)
		require.ErrorIs(t, err, io.EOF)
	}

	assert.Len(t, input.strays, 2)

	for offset := range int64(maxStrays) {
		input.addStray(offset + 1000)
	}

	assert.Len(t, input.strays, maxStrays)
	assert.Equal(t, int64(strayShare), input.resumes(strayShare-1))
	assert.Equal(t, int64(strayShare), input.resumes(strayShare))
	assert.Equal(t, int64(1000), input.resumes(1000))
}
