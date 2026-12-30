// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestCutOgg cuts an Ogg file at every byte after its metadata. STREAMINFO has no length, so only the pages can show a
// cut between two frames. The stream ends the same way after every seek. The small pages leave some without the end of
// a packet, whose headers hold bytes that a frame can start with.
func TestCutOgg(t *testing.T) {
	t.Parallel()

	const (
		size   = 80
		frames = 6
	)

	made := flactest.FixedRecording(41, 2, frames, size)

	for _, segments := range []int{1, 5} {
		t.Run(fmt.Sprintf("%d segments", segments), func(t *testing.T) {
			t.Parallel()

			pages := flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(
				flactest.FixedInfo(size, 0), made.Frames...,
			)
			whole := slices.Concat(pages...)

			// The first pages hold the metadata and the first frame.
			for kept := len(slices.Concat(pages[:3]...)); kept <= len(whole); kept++ {
				want := io.ErrUnexpectedEOF
				if kept == len(whole) {
					want = io.EOF
				}

				streamed, err := flac.OpenStream(t.Context(), iotest.HalfReader(bytes.NewReader(whole[:kept])))
				require.NoError(t, err)

				samples, err := flactest.ReadAll(streamed.Read, 1000)
				require.Equal(t, want, err, "%d bytes", kept)

				opened, err := flac.Open(t.Context(), bytes.NewReader(whole[:kept]))
				require.NoError(t, err)

				length, _ := opened.Len()

				for _, target := range []int64{length, 0, length / 2, length - 1, length} {
					require.NoError(t, opened.Seek(t.Context(), target))

					rest, err := flactest.ReadAll(opened.Read, 1000)
					require.Equal(t, want, err, "%d bytes from sample %d", kept, target)
					require.True(t, slices.Equal(samples[2*target:], rest), "%d bytes from sample %d", kept, target)
				}
			}
		})
	}
}

// TestCutOggLength checks which Ogg files without a flag on their last page count as cut. The length in STREAMINFO
// decides when the stream ends there.
func TestCutOggLength(t *testing.T) {
	t.Parallel()

	const (
		size   = 80
		frames = 4
	)

	made, second := flactest.FixedRecording(42, 2, frames, size), flactest.FixedRecording(43, 2, frames, size)

	// unflagged returns the pages of a stream that lack the empty last page with the flag.
	unflagged := func(serial uint32, total uint64, recording *flactest.Recording) []byte {
		pages := flactest.OggStream{Segments: 2, Serial: serial}.Pages(
			flactest.FixedInfo(size, total), append(slices.Clone(recording.Frames), nil)...,
		)

		return slices.Concat(pages[:len(pages)-1]...)
	}

	video := func(flags byte) []byte { return flactest.OggPacket(flactest.OtherSerial, flags, "video") }
	last := flactest.OggPacket(flactest.FLACSerial, flactest.OggLast, "")

	// Each case has a file and how it ends.
	for name, tt := range map[string]struct {
		data []byte
		want error
	}{
		"no length":            {unflagged(flactest.FLACSerial, 0, made), io.ErrUnexpectedEOF},
		"the right length":     {unflagged(flactest.FLACSerial, frames*size, made), io.EOF},
		"a length too low":     {unflagged(flactest.FLACSerial, size, made), io.ErrUnexpectedEOF},
		"an empty last page":   {append(unflagged(flactest.FLACSerial, 0, made), last...), io.EOF},
		"a tag after the flag": {slices.Concat(unflagged(flactest.FLACSerial, 0, made), last, []byte("TAG")), io.EOF},
		"a page of a video":    {append(unflagged(flactest.FLACSerial, 0, made), video(0)...), io.ErrUnexpectedEOF},
		"another file after it": {
			append(unflagged(flactest.FLACSerial, 0, made), video(flactest.OggFirst)...), io.ErrUnexpectedEOF,
		},
		"other bytes at the end": {append(unflagged(flactest.FLACSerial, 0, made), "other"...), io.EOF},
		"a second stream": {
			append(unflagged(flactest.FLACSerial, frames*size, made), unflagged(flactest.LaterSerial, 0, second)...),
			io.ErrUnexpectedEOF,
		},
		"a second stream without audio": {
			slices.Concat(
				unflagged(flactest.FLACSerial, 0, made), last,
				unflagged(flactest.LaterSerial, 0, new(flactest.Recording)),
			),
			io.EOF,
		},
		"a native file": {append(flactest.FixedInfo(size, 0), made.From(0)...), io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opened, err := flac.Open(t.Context(), bytes.NewReader(tt.data))
			require.NoError(t, err)

			streamed, err := flac.OpenStream(t.Context(), iotest.OneByteReader(bytes.NewReader(tt.data)))
			require.NoError(t, err)

			for _, decoder := range []*flac.Decoder{opened, streamed} {
				samples, err := flactest.ReadAll(decoder.Read, 1000)
				assert.Equal(t, tt.want, err)
				assert.Equal(t, made.Samples, samples[:len(made.Samples)])
				assert.Zero(t, decoder.Stats().Silenced)
			}
		})
	}
}

// TestCutOggEmpty checks an Ogg file without audio. Encoders put no flag on its last page, so it is no cut.
func TestCutOggEmpty(t *testing.T) {
	t.Parallel()

	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), nil)

	decoder, err := flac.Open(t.Context(), bytes.NewReader(pages[0]))
	require.NoError(t, err)

	_, err = decoder.Read(make([]int32, 2))
	assert.Equal(t, io.EOF, err)
}

// TestRepeatCut checks a stream that repeats frames and is cut in its last one. Only Open can tell that no other stream
// has started, so that the silence for that frame completes the length in STREAMINFO.
func TestRepeatCut(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(29, 2, 6, size)
	data := slices.Concat(flactest.FixedInfo(size, 6*size), made.Part(0, 4), made.Part(2, 5), made.Frames[5][:100])

	opened := openBoth(t, data)

	for decoder, want := range map[*flac.Decoder]error{opened[0]: io.EOF, opened[1]: io.ErrUnexpectedEOF} {
		_, err := flactest.ReadAll(decoder.Read, 1000)
		assert.Equal(t, want, err)
		assert.EqualValues(t, 6*size, decoder.Position())
		assert.EqualValues(t, size, decoder.Stats().Silenced)
	}
}
