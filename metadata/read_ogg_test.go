// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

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

// TestReadOgg checks that a stream in Ogg gives the same blocks as without, whatever the size of its pages and
// whatever comes before them. Without a FLAC stream in it, there is no marker.
func TestReadOgg(t *testing.T) {
	t.Parallel()

	cover := flactest.Block{
		Type: flactest.TypePicture, Body: flactest.Picture{Type: 3, Data: bytes.Repeat([]byte{1, 2, 3}, 40_000)}.Bytes(),
	}
	broken := flactest.Block{Type: flactest.TypePicture, Body: frontBlock.Body[:20]}
	head := flactest.Stream(infoBlock, tagsBlock, cover, broken, backBlock)

	want, err := Read(bytes.NewReader(head))
	require.NoError(t, err)

	other := flactest.OggPacket(2, flactest.OggFirst, "\x01vorbis")

	for _, segments := range []int{1, 100, 255} {
		pages := flactest.OggStream{Segments: segments, Serial: 1}.Pages(head, append(frameHead, "audio"...))
		whole := slices.Concat(pages...)

		// Each case has the same pages, alone or with other bytes.
		for name, file := range map[string][]byte{
			"alone":                 whole,
			"after a tag":           append(flactest.ID3v2{Body: 9, Footer: true}.Bytes(), whole...),
			"with another stream":   append(slices.Clone(other), whole...),
			"with bytes in between": slices.Concat(pages[0], []byte("junk"), slices.Concat(pages[1:]...)),
		} {
			t.Run(fmt.Sprintf("%s, %d segments", name, segments), func(t *testing.T) {
				t.Parallel()

				got, failure := Read(iotest.HalfReader(bytes.NewReader(file)))
				require.NoError(t, failure)
				assert.Equal(t, want, got)
			})
		}
	}

	_, err = Read(bytes.NewReader(append(slices.Clone(other), other...)))
	require.ErrorIs(t, err, ErrNoMarker)

	_, err = Read(io.MultiReader(bytes.NewReader(other), iotest.ErrReader(flactest.ErrBroken)))
	require.ErrorIs(t, err, flactest.ErrBroken)
}

// TestReadOggFailure checks a source that fails after the first page of a stream in Ogg. Read gives the STREAMINFO in
// that page along with the error of the source.
func TestReadOggFailure(t *testing.T) {
	t.Parallel()

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	page := flactest.OggStream{Segments: 1, Serial: 1}.Pages(flactest.FixedInfo(80, 8, comment))[0]

	for _, failure := range []error{flactest.ErrBroken, io.ErrUnexpectedEOF} {
		blocks, err := Read(io.MultiReader(bytes.NewReader(page), &flactest.Steps{{Data: nil, Err: failure}}))

		require.ErrorIs(t, err, failure)
		assert.Equal(t, int64(8), blocks.StreamInfo.Samples)
	}
}
