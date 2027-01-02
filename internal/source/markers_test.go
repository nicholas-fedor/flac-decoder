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

// TestMarkers checks where a search stops at a marker. It goes past every marker after one that it has been told to pass,
// up to the next frame or move.
func TestMarkers(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(16, 0)
	size := int64(len(info))

	input, err := NewFile(t.Context(), bytes.NewReader(bytes.Repeat(info, 4)))
	require.NoError(t, err)

	// expect searches up to the next marker, which is where a stream starts.
	expect := func(want int64) {
		t.Helper()

		_, failure := input.FindHeader(t.Context(), NoLimit)
		require.ErrorIs(t, failure, ErrMarker)
		assert.Equal(t, want, input.Place().Offset)
	}

	expect(0)

	// Only a search that starts at the offset or after it stops.
	input.StopAtMarkers(1)
	input.Pass(1)
	expect(size)

	input.PassMarker()
	assert.True(t, input.AfterMarker())

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.EOF, err)

	input.MoveTo(timeline.Place{Offset: size, Sample: 0, Stream: 0})
	assert.False(t, input.AfterMarker())
	expect(size)

	input.PassMarker()
	input.FoundFrame()
	input.Pass(1)
	assert.False(t, input.AfterMarker())
	expect(2 * size)

	input.Release(0)
	input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.EOF, err)
}

// TestCopiesStart checks which markers have the same STREAMINFO after them. A read error is given, and the end of the
// stream inside the block is none.
func TestCopiesStart(t *testing.T) {
	t.Parallel()

	start := flactest.FixedInfo(80, 7)

	blocks, err := metadata.Read(bytes.NewReader(start))
	require.NoError(t, err)

	// want reports whether the marker has the same STREAMINFO after it.
	for name, tt := range map[string]struct {
		stream io.Reader
		want   bool
		err    error
	}{
		"a copy":           {iotest.OneByteReader(bytes.NewReader(start)), true, nil},
		"another stream":   {bytes.NewReader(flactest.FixedInfo(80, 8)), false, nil},
		"a cut block":      {bytes.NewReader(start[:len(start)-1]), false, nil},
		"a failing stream": {io.MultiReader(bytes.NewReader(start[:20]), iotest.ErrReader(flactest.ErrBroken)), false, flactest.ErrBroken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := New(t.Context(), tt.stream)

			copies, failure := input.CopiesStart(blocks.StreamInfo)
			require.ErrorIs(t, failure, tt.err)
			assert.Equal(t, tt.want, copies)
			assert.Zero(t, input.Place().Offset)
		})
	}
}

// TestDeclared checks which STREAMINFO a source notes while a search passes over it, in every size of read.
func TestDeclared(t *testing.T) {
	t.Parallel()

	first, second := flactest.FixedInfo(80, 7), flactest.FixedInfo(80, 8)
	whole := flactest.Noise(1, 2, 80, 16).Frame(0)

	blocks, err := metadata.Read(bytes.NewReader(second))
	require.NoError(t, err)

	var none metadata.StreamInfo

	want := blocks.StreamInfo

	// The metadata of the second stream holds the marker of other data.
	picture := flactest.FixedInfo(80, 8, flactest.Block{Type: flactest.TypeApplication, Body: append([]byte("test"), first...)})

	// want is the STREAMINFO that the source notes.
	for name, tt := range map[string]struct {
		stream []byte
		want   metadata.StreamInfo
	}{
		"another stream":           {slices.Concat(second, whole), want},
		"after other bytes":        {slices.Concat(make([]byte, 50), second, whole), want},
		"a marker in its metadata": {slices.Concat(picture, whole), want},
		"a cut block":              {second[:len(second)-1], none},
		"no STREAMINFO":            {slices.Concat([]byte(flactest.Marker), whole), none},
		"no metadata":              {whole, none},
		"a cut header after it":    {append(slices.Clone(second[:10]), whole[:2]...), none},
		"before a page":            {slices.Concat([]byte("junk"), flactest.OggDecoy(flactest.OggFirst)), none},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ends := make([]error, 0, 2)

			for _, stream := range []io.Reader{bytes.NewReader(tt.stream), iotest.OneByteReader(bytes.NewReader(tt.stream))} {
				input := newSource(stream)
				input.FoundMarker()

				input.FoundFrame()

				_, failure := input.FindHeader(t.Context(), NoLimit)
				if tt.want != none {
					require.NoError(t, failure)
				}

				assert.Equal(t, tt.want, input.Declared())

				ends = append(ends, failure)
			}

			assert.Equal(t, ends[0], ends[1])
		})
	}
}

// TestDeclaredScope checks that a source notes no STREAMINFO before the first frame, in a search with a limit or in one
// that stops at markers. A move or the use of a frame forgets the one that it has noted, and a return knows it again.
func TestDeclaredScope(t *testing.T) {
	t.Parallel()

	var none metadata.StreamInfo

	data := slices.Concat(flactest.FixedInfo(80, 8), flactest.Noise(1, 2, 80, 16).Frame(0))

	open := func() *Source {
		input, err := NewFile(t.Context(), bytes.NewReader(data))
		require.NoError(t, err)

		input.Release(0)

		return input
	}

	input := open()

	_, err := input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)
	assert.Equal(t, none, input.Declared())

	// The search uses every byte before its limit.
	input = open()
	input.FoundFrame()

	_, err = input.FindHeader(t.Context(), 40)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, none, input.Declared())
	assert.True(t, input.Exhausted(40))

	input = open()
	input.FoundFrame()
	input.StopAtMarkers(0)

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.ErrorIs(t, err, ErrMarker)
	assert.Equal(t, none, input.Declared())

	input.Release(0)

	start := input.Mark()

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)

	declared, found := input.Declared(), input.Mark()
	assert.Equal(t, int64(8), declared.Samples)

	input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})
	assert.Equal(t, none, input.Declared())

	input.Return(found)
	assert.Equal(t, declared, input.Declared())
	assert.Equal(t, found, input.Mark())

	input.PassFrame(1)
	assert.Equal(t, none, input.Declared())

	// The source knows again that a frame has come.
	input.Return(start)

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)
	assert.Equal(t, declared, input.Declared())
}

// TestDeclaredFailure checks that a search that fails inside the STREAMINFO of another stream uses none of it.
func TestDeclaredFailure(t *testing.T) {
	t.Parallel()

	start := flactest.FixedInfo(80, 8)

	input := New(t.Context(), io.MultiReader(bytes.NewReader(start[:20]), iotest.ErrReader(flactest.ErrBroken)))
	input.FoundMarker()
	input.FoundFrame()

	_, err := input.FindHeader(t.Context(), NoLimit)
	require.ErrorIs(t, err, flactest.ErrBroken)
	assert.Zero(t, input.Place().Offset)
}

// TestStopAt checks that a search ends at the offset where the source stops, and still notes the STREAMINFO before it.
// It also ends once there has been enough work. Without these limits, the search goes on to the next frame.
func TestStopAt(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(80, 8)
	end := int64(len(head) + 3*readSize)

	input, err := NewFile(t.Context(), bytes.NewReader(slices.Concat(
		head, make([]byte, 100*readSize), flactest.Noise(1, 2, 80, 16).Frame(0),
	)))
	require.NoError(t, err)

	input.FoundMarker()
	input.FoundFrame()
	input.StopAt(end, NoLimit)

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, int64(8), input.Declared().Samples)
	assert.LessOrEqual(t, input.offset, end+readSize)

	// The limit of the search counts when it comes first.
	input.MoveTo(timeline.Place{Offset: 0, Sample: 0, Stream: 0})

	_, err = input.FindHeader(t.Context(), 40)
	require.Equal(t, io.EOF, err)
	assert.LessOrEqual(t, input.offset, end)

	// The work counts the bytes too.
	input.StopAt(NoLimit, input.Work.Done+2*readSize)

	start := input.offset

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.Equal(t, io.EOF, err)
	assert.LessOrEqual(t, input.offset, start+3*readSize)

	input.StopAt(NoLimit, NoLimit)

	_, err = input.FindHeader(t.Context(), NoLimit)
	require.NoError(t, err)
}
