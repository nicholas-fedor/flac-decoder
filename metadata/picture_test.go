// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestParsePicture covers a front cover, a picture of a reserved type with no text or data, and
// bytes after the picture.
func TestParsePicture(t *testing.T) {
	t.Parallel()

	front := flactest.Picture{
		Type: 3, MediaType: "image/gif", Description: "Größe", Width: 640, Height: 480, Depth: 8, Colors: 256,
		Data: []byte("GIF89a"),
	}

	picture, err := ParsePicture(append(front.Bytes(), 1, 2, 3))

	require.NoError(t, err)
	assert.Equal(t, Picture{
		Type: PictureFrontCover, MediaType: "image/gif", Description: "Größe", Width: 640, Height: 480, Depth: 8,
		Colors: 256, Data: []byte("GIF89a"),
	}, picture)

	picture, err = ParsePicture(flactest.Picture{Type: 1<<32 - 1}.Bytes())

	require.NoError(t, err)
	assert.Equal(t, Picture{Type: 1<<32 - 1, Data: []byte{}}, picture)
}

// TestParsePictureMalformed checks that every cut of a picture is malformed.
func TestParsePictureMalformed(t *testing.T) {
	t.Parallel()

	whole := flactest.Picture{MediaType: "a/b", Description: "c", Data: []byte{1, 2}}.Bytes()

	for cut := range whole {
		picture, err := ParsePicture(whole[:cut])

		require.ErrorIs(t, err, ErrMalformed, "cut to %d bytes", cut)
		assert.Zero(t, picture)
	}
}

// TestPictureTypes checks the values at both ends of the defined types and that of the front cover.
func TestPictureTypes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, PictureOther, PictureType(0))
	assert.Equal(t, PictureFrontCover, PictureType(3))
	assert.Equal(t, PicturePublisherLogo, PictureType(20))
}

// TestPictureURI covers a picture given as a URI and one given as data.
func TestPictureURI(t *testing.T) {
	t.Parallel()

	uri, ok := Picture{MediaType: "-->", Data: []byte("cover.png")}.URI()
	assert.True(t, ok)
	assert.Equal(t, "cover.png", uri)

	uri, ok = Picture{MediaType: "image/png", Data: []byte("cover.png")}.URI()
	assert.False(t, ok)
	assert.Empty(t, uri)
}
