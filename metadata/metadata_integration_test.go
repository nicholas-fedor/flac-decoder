// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata_test

import (
	"bytes"
	"image/png"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// open opens the file that holds a block of every type, and closes it when the test ends.
func open(t *testing.T) *os.File {
	t.Helper()

	file, err := os.Open("testdata/tagged.flac")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, file.Close()) })

	return file
}

// TestTaggedFile reads every block of a file that the reference encoder and tagger wrote, then
// follows its seek points to the frames they name.
func TestTaggedFile(t *testing.T) {
	t.Parallel()

	file := open(t)
	blocks, err := metadata.Read(file)
	require.NoError(t, err)

	info := blocks.StreamInfo
	assert.Equal(t, 44100, info.SampleRate)
	assert.Equal(t, 2, info.Channels)
	assert.Equal(t, 16, info.BitDepth)
	assert.Equal(t, int64(44100), info.Samples)
	assert.Equal(t, 4096, info.MinBlockSize)
	assert.Equal(t, 4096, info.MaxBlockSize)
	assert.NotZero(t, info.MD5)

	assert.Contains(t, blocks.VorbisComment.Vendor, "libFLAC")
	assert.Equal(t, []metadata.Field{
		{Name: "TITLE", Value: "Tone"},
		{Name: "ARTIST", Value: "First Artist"},
		{Name: "artist", Value: "Second Artist"},
		{Name: "COMMENT", Value: "Größe = 440 Hz"},
	}, blocks.VorbisComment.Fields)

	assert.Equal(t, []metadata.Application{{ID: "test", Data: []byte("data")}}, blocks.Applications)

	assert.Equal(t, []metadata.CueSheet{{
		Catalog: "1234567890123", LeadIn: 88200, CD: true,
		Tracks: []metadata.CueTrack{
			{ISRC: "ABCDE1234567", Number: 1, Indexes: []metadata.CueIndex{{Offset: 0, Number: 1}}},
			{
				Offset: 17640, Number: 2, PreEmphasis: true,
				Indexes: []metadata.CueIndex{{Offset: 0, Number: 0}, {Offset: 5880, Number: 1}},
			},
			{Offset: 44100, Number: 170},
		},
	}}, blocks.CueSheets)

	audio, err := io.ReadAll(file)
	require.NoError(t, err)
	require.Len(t, blocks.SeekTable, 3)

	for _, point := range blocks.SeekTable {
		head, err := frame.Parse(audio[point.Offset:])

		require.NoError(t, err)
		assert.Equal(t, point.Sample, head.FirstSample(info.MaxBlockSize))
		assert.Equal(t, point.BlockSize, head.BlockSize)
	}
}

// TestTaggedFilePictures reads only the pictures of a file and decodes them.
func TestTaggedFilePictures(t *testing.T) {
	t.Parallel()

	blocks, err := metadata.Read(open(t), metadata.TypePicture)
	require.NoError(t, err)
	assert.Zero(t, blocks.StreamInfo)
	assert.Empty(t, blocks.VorbisComment.Fields)
	require.Len(t, blocks.Pictures, 2)

	front, back := blocks.Pictures[0], blocks.Pictures[1]

	assert.Equal(t, metadata.PictureFrontCover, front.Type)
	assert.Equal(t, "Front", front.Description)
	assert.Equal(t, metadata.PictureBackCover, back.Type)
	assert.Equal(t, "Back", back.Description)

	for _, picture := range blocks.Pictures {
		assert.Equal(t, "image/png", picture.MediaType)

		config, err := png.DecodeConfig(bytes.NewReader(picture.Data))

		require.NoError(t, err)
		assert.Equal(t, int(picture.Width), config.Width)
		assert.Equal(t, int(picture.Height), config.Height)
	}
}
