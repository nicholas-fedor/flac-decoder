// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestCutBetweenFrames checks that only the length in STREAMINFO tells that whole frames are missing at
// the end.
func TestCutBetweenFrames(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 3, 80)

	for total, want := range map[uint64]error{0: io.EOF, 200: io.EOF, 240: io.EOF, 241: io.ErrUnexpectedEOF} {
		for _, walker := range startBoth(t, append(flactest.FixedInfo(80, total), made.From(0)...)) {
			got, err := flactest.ReadAll(walker.Read, 64)
			require.Equal(t, want, err, "%d samples in STREAMINFO", total)
			assert.Equal(t, made.Samples, got)
			assert.Equal(t, int64(240), walker.Index())
		}
	}
}

// TestCutBetweenPages checks an Ogg stream that lacks its last page. It has all of its frames only when it ends at the
// length in STREAMINFO.
func TestCutBetweenPages(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 3, 80)

	for total, want := range map[uint64]error{0: io.ErrUnexpectedEOF, 160: io.EOF, 80: io.ErrUnexpectedEOF} {
		pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(
			flactest.FixedInfo(80, total), made.Frames...,
		)

		for _, walker := range startBoth(t, slices.Concat(pages[:len(pages)-1]...)) {
			got, err := flactest.ReadAll(walker.Read, 64)
			require.Equal(t, want, err, "%d samples in STREAMINFO", total)
			assert.Equal(t, made.Samples[:2*160], got)
		}
	}
}

// TestCutStream checks that a stream that ends inside a frame gives every whole frame, then an error
// that stays, wherever the sync code is whole. The cut frame gives silence once its header is whole.
func TestCutStream(t *testing.T) {
	t.Parallel()

	first, second := flactest.Noise(13, 2, 80, 16), flactest.Noise(14, 2, 80, 16)
	whole, last := first.Frame(0), second.Frame(1)

	// The sync code takes two bytes.
	for kept := 2; kept < len(last); kept++ {
		want := first.Interleaved()
		if kept >= len(second.Header(1).Bytes()) {
			want = append(want, make([]int32, 2*80)...)
		}

		for _, walker := range startBoth(t, slices.Concat(whole, last[:kept])) {
			got, err := flactest.ReadAll(walker.Read, 1000)
			require.Equal(t, io.ErrUnexpectedEOF, err)
			assert.Equal(t, want, got, "%d bytes kept", kept)
			assert.Equal(t, int64(len(want)/2), walker.Index())

			_, err = walker.Read(make([]int32, 2))
			assert.Equal(t, io.ErrUnexpectedEOF, err)
		}
	}
}

// TestCutAtLength checks how a stream ends whose last frame is cut. Silence takes the place of that frame, so the
// stream has all of its length when it goes exactly up to that in STREAMINFO. Any other length is no proof of that. When a whole frame
// ends there, a cut frame after it belongs to something else.
func TestCutAtLength(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 3, 80)
	cut := made.From(0)[:len(made.From(0))-20]

	// Each case has the length in STREAMINFO, what follows the metadata, the number of samples and how the stream ends.
	for name, test := range map[string]struct {
		total   uint64
		frames  []byte
		samples int
		want    error
	}{
		"the right length":         {240, cut, 240, io.EOF},
		"no length":                {0, cut, 240, io.ErrUnexpectedEOF},
		"a length too low":         {239, cut, 240, io.ErrUnexpectedEOF},
		"a length too high":        {241, cut, 240, io.ErrUnexpectedEOF},
		"cut in an earlier frame":  {240, made.From(0)[:len(made.Frames[0])+100], 160, io.ErrUnexpectedEOF},
		"cut in the header":        {240, made.From(0)[:len(made.Part(0, 2))+4], 160, io.ErrUnexpectedEOF},
		"part of a frame after it": {240, append(slices.Clone(made.From(0)), made.Frames[2][:100]...), 240, io.ErrUnexpectedEOF},
		"the start of another stream": {
			240, slices.Concat(made.From(0), flactest.FixedInfo(80, 480), made.Frames[0][:100]), 240, io.ErrUnexpectedEOF,
		},
		"another stream that is cut": {240, append(slices.Clone(made.From(0)), cut...), 480, io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := startStream(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, test.total), test.frames...)))
			require.NoError(t, err)

			got, err := flactest.ReadAll(walker.Read, 64)
			assert.Equal(t, test.want, err)
			assert.Len(t, got, 2*test.samples)

			_, err = walker.Read(make([]int32, 2))
			assert.Equal(t, test.want, err)
		})
	}
}

// TestDamagedEnd checks that damaged frames with no whole frame after them give silence too.
func TestDamagedEnd(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(30, 2, 6, 80)
	made.Frames[4][50] ^= 1
	made.Frames[5][50] ^= 1

	// Each case has what follows two damaged frames, and how the stream then ends.
	tests := []struct {
		name            string
		after           []byte
		want            error
		silent, resyncs int
	}{
		{"end of the stream", nil, io.EOF, 2, 0},
		{"a damaged frame of another format", flactest.Damaged(flactest.Noise(31, 1, 80, 16).Frame(6)), io.EOF, 2, 0},
		{"a damaged frame far ahead", flactest.Damaged(flactest.Noise(31, 2, 80, 16).Frame(200)), io.EOF, 2, 0},
		{"a damaged frame from before", flactest.Damaged(flactest.Noise(31, 2, 80, 16).Frame(2)), io.EOF, 2, 0},
		{"a whole frame of another format", flactest.Noise(31, 1, 80, 16).Frame(6), ErrFormatChanged, 2, 1},
		{"a cut frame", flactest.Noise(31, 2, 80, 16).Frame(6)[:100], io.ErrUnexpectedEOF, 3, 0},
		{"a cut frame of another format", flactest.Noise(31, 1, 80, 16).Frame(6)[:100], io.ErrUnexpectedEOF, 2, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			want := append(slices.Clone(made.Samples[:2*4*80]), make([]int32, 2*80*tt.silent)...)

			for _, walker := range startBoth(t, slices.Concat(flactest.FixedInfo(80, 0), made.From(0), tt.after)) {
				got, err := flactest.ReadAll(walker.Read, 100)
				require.Equal(t, tt.want, err)
				assert.Equal(t, want, got)
				assert.Equal(t, int64(len(want)/2), walker.Index())
				assert.Equal(t, Stats{Frames: 4, Resyncs: int64(tt.resyncs), Silenced: int64(80 * tt.silent)}, walker.Stats)
			}
		})
	}
}
