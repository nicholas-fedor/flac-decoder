// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"errors"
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

// TestEndMetadata checks whether a frame comes right after the metadata. Only a file goes past metadata that no frame
// follows.
func TestEndMetadata(t *testing.T) {
	t.Parallel()

	head, whole := flactest.FixedInfo(100, 0), flactest.Noise(1, 2, 100, 16).Frame(0)

	// after is what follows the metadata, and want reports whether that is a frame.
	for name, tt := range map[string]struct {
		after io.Reader
		want  bool
		err   error
	}{
		"a frame":          {bytes.NewReader(whole), true, nil},
		"other bytes":      {bytes.NewReader(slices.Concat([]byte("o"), whole)), false, nil},
		"a cut header":     {bytes.NewReader(whole[:3]), false, nil},
		"nothing":          {bytes.NewReader(nil), false, nil},
		"a failing stream": {iotest.ErrReader(flactest.ErrBroken), false, flactest.ErrBroken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(io.MultiReader(bytes.NewReader(head), iotest.OneByteReader(tt.after)))

			_, err := metadata.Read(input)
			require.NoError(t, err)

			start, err := input.EndMetadata(timeline.Place{Offset: 0, Sample: timeline.Unknown, Stream: 0}, nil)
			require.ErrorIs(t, err, tt.err)

			// The stream itself counts from the end of the metadata.
			want := timeline.Place{Offset: 0, Sample: timeline.Unknown, Stream: 0}

			switch {
			case tt.want:
				want.Offset = int64(len(head))
			case tt.err == nil:
				want.Stream = -int64(len(head))
			default:
			}

			assert.Equal(t, want, start)
			assert.Equal(t, want, input.Place())
		})
	}

	for want, end := range map[error]int64{nil: int64(len(head)), io.ErrUnexpectedEOF: 0} {
		data := append(slices.Clone(head), whole...)
		stream := newSource(bytes.NewReader(data))

		file, err := NewFile(t.Context(), bytes.NewReader(data))
		require.NoError(t, err)

		for _, input := range []*Source{stream, file} {
			_, err = metadata.Read(input)
			require.NoError(t, err)

			start, failure := input.EndMetadata(timeline.Place{Offset: 0, Sample: timeline.Unknown, Stream: 0}, want)
			require.NoError(t, failure)
			assert.Equal(t, end, start.Offset, "after the error %v", want)

			// Nothing shows where damaged metadata ends.
			assert.Equal(t, want != nil, start.Stream < 0, "after the error %v", want)
			assert.LessOrEqual(t, input.Place().Stream, int64(0), "after the error %v", want)
		}

		assert.Equal(t, end, stream.Place().Offset)
		assert.Equal(t, int64(len(head)), file.Place().Offset)
	}
}

// TestEndMetadataAgain checks that offsets start at the same number after any damaged metadata, however often the source
// has read some before.
func TestEndMetadataAgain(t *testing.T) {
	t.Parallel()

	input := newSource(bytes.NewReader(pattern(300)))

	first, err := input.EndMetadata(input.Place(), io.ErrUnexpectedEOF)
	require.NoError(t, err)
	assert.Negative(t, first.Stream)

	for range 3 {
		again, err := input.EndMetadata(input.Place(), io.ErrUnexpectedEOF)
		require.NoError(t, err)
		assert.Equal(t, first, again)
		assert.Equal(t, first, input.Place())
	}
}

// TestEndMetadataEmpty checks metadata with another stream after it, whole or damaged. The source goes to the marker of
// that one. Bytes that only look like its start do not count.
func TestEndMetadataEmpty(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(100, 0)

	// after is what follows the metadata, and fails reports whether the source fails after that.
	for name, tt := range map[string]struct {
		after []byte
		fails bool
		want  error
	}{
		"another stream":              {head, false, ErrMarker},
		"the start of another stream": {head[:8], false, ErrMarker},
		"a cut start":                 {head[:7], false, nil},
		"a marker alone":              {append([]byte(flactest.Marker), "other"...), false, nil},
		"other bytes before it":       {append([]byte("o"), head...), false, nil},
		"a failing stream":            {head[:7], true, flactest.ErrBroken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, damage := range []error{nil, io.ErrUnexpectedEOF} {
				stream := io.MultiReader(bytes.NewReader(head), iotest.OneByteReader(bytes.NewReader(tt.after)))
				if tt.fails {
					stream = io.MultiReader(stream, iotest.ErrReader(flactest.ErrBroken))
				}

				input := newSource(stream)

				_, err := metadata.Read(input)
				require.NoError(t, err)

				_, err = input.EndMetadata(input.Place(), damage)
				require.ErrorIs(t, err, tt.want)

				if errors.Is(tt.want, ErrMarker) {
					assert.Equal(t, int64(len(head)), input.Place().Offset)
				} else {
					assert.Zero(t, input.Place().Offset)
				}
			}
		})
	}
}
