// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// contentSize returns the number of bytes in the strings and data of blocks.
func contentSize(blocks Blocks) int {
	size := len(blocks.VorbisComment.Vendor)

	for _, field := range blocks.VorbisComment.Fields {
		size += len(field.Name) + len(field.Value)
	}

	for _, application := range blocks.Applications {
		size += len(application.ID) + len(application.Data)
	}

	for _, picture := range blocks.Pictures {
		size += len(picture.MediaType) + len(picture.Description) + len(picture.Data)
	}

	return size
}

// FuzzRead checks that a reader that seeks and one that does not give the same blocks, the same
// error and the same position, and that the blocks hold no more than the stream does.
//
// The seed corpus holds the start of a file with every type of block, natively and in Ogg, a stream after an ID3v2
// tag and a stream whose blocks lead into the audio.
func FuzzRead(f *testing.F) {
	for _, name := range []string{"testdata/tagged.flac", "testdata/tagged.oga"} {
		data, err := os.ReadFile(name)
		require.NoError(f, err)

		f.Add(data[:1300])
	}

	f.Add(slices.Concat(flactest.ID3v2{Body: 5, Footer: true}.Bytes(), flactest.Stream(infoBlock, tagsBlock)))
	f.Add(brokenStream)

	f.Fuzz(func(t *testing.T, stream []byte) {
		seeking, reading := bytes.NewReader(stream), bytes.NewReader(stream)

		blocks, err := Read(seeking)
		again, againErr := Read(io.MultiReader(reading))

		assert.Equal(t, fmt.Sprint(err), fmt.Sprint(againErr))
		assert.Equal(t, blocks, again)
		assert.LessOrEqual(t, contentSize(blocks), len(stream))

		if err == nil {
			assert.Equal(t, seeking.Len(), reading.Len())
		}
	})
}

// FuzzParseVorbisComment checks that the fields of a parsed comment parse back from their own
// encoding, and that every field is found by its name.
//
// The seed corpus holds a comment with repeated names and one with a count that is too high.
func FuzzParseVorbisComment(f *testing.F) {
	f.Add(flactest.VorbisComment{Vendor: "v", Fields: []string{"A=1", "a=2", "none", "="}}.Bytes())
	f.Add([]byte{0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 2, 0, 0, 0, 'A', '='})

	f.Fuzz(func(t *testing.T, body []byte) {
		comment, err := ParseVorbisComment(body)
		if err != nil {
			require.ErrorIs(t, err, ErrMalformed)
			assert.Zero(t, comment)

			return
		}

		encoded := flactest.VorbisComment{Vendor: comment.Vendor}

		for _, field := range comment.Fields {
			assert.NotContains(t, field.Name, "=")
			assert.Contains(t, comment.Values(field.Name), field.Value)

			encoded.Fields = append(encoded.Fields, field.Name+"="+field.Value)
		}

		again, err := ParseVorbisComment(encoded.Bytes())
		require.NoError(t, err)
		assert.Equal(t, comment, again)
		assert.LessOrEqual(t, len(encoded.Bytes()), len(body)+4)
	})
}

// FuzzParsePicture checks that a parsed picture encodes to the bytes it was parsed from.
//
// The seed corpus holds a front cover and a picture given as a URI.
func FuzzParsePicture(f *testing.F) {
	f.Add(flactest.Picture{Type: 3, MediaType: "image/png", Description: "d", Width: 1, Data: []byte{1, 2}}.Bytes())
	f.Add(flactest.Picture{MediaType: "-->", Data: []byte("cover.png")}.Bytes())

	f.Fuzz(func(t *testing.T, body []byte) {
		picture, err := ParsePicture(body)
		if err != nil {
			require.ErrorIs(t, err, ErrMalformed)
			assert.Zero(t, picture)

			return
		}

		encoded := flactest.Picture{
			Type: uint32(picture.Type), MediaType: picture.MediaType, Description: picture.Description,
			Width: picture.Width, Height: picture.Height, Depth: picture.Depth, Colors: picture.Colors,
			Data: picture.Data,
		}.Bytes()

		require.LessOrEqual(t, len(encoded), len(body))
		assert.Equal(t, body[:len(encoded)], encoded)
	})
}

// FuzzParseCueSheet checks that a parsed cue sheet has a track and parses back from its own encoding,
// and that its tracks and index points fit the body.
//
// The seed corpus holds the cue sheet of a CD.
func FuzzParseCueSheet(f *testing.F) {
	f.Add(disc.Bytes())

	f.Fuzz(func(t *testing.T, body []byte) {
		sheet, err := ParseCueSheet(body)
		if err != nil {
			require.ErrorIs(t, err, ErrMalformed)
			assert.Zero(t, sheet)

			return
		}

		require.NotEmpty(t, sheet.Tracks)

		encoded := flactest.CueSheet{Catalog: sheet.Catalog, LeadIn: uint64(sheet.LeadIn)}
		if sheet.CD {
			encoded.Flags = flactest.CueCD
		}

		for _, track := range sheet.Tracks {
			raw := flactest.CueTrack{Offset: uint64(track.Offset), Number: byte(track.Number), ISRC: track.ISRC}

			if track.Data {
				raw.Flags |= flactest.CueData
			}

			if track.PreEmphasis {
				raw.Flags |= flactest.CuePreEmphasis
			}

			for _, index := range track.Indexes {
				raw.Indexes = append(raw.Indexes, flactest.CueIndex{Offset: uint64(index.Offset), Number: byte(index.Number)})
			}

			encoded.Tracks = append(encoded.Tracks, raw)
		}

		again, err := ParseCueSheet(encoded.Bytes())
		require.NoError(t, err)
		assert.Equal(t, sheet, again)
		assert.LessOrEqual(t, len(encoded.Bytes()), len(body))
	})
}

// FuzzParseSeekTable checks that a table gives no more points than it has room for, and none that is
// negative.
//
// The seed corpus holds a table with a placeholder and a partial point.
func FuzzParseSeekTable(f *testing.F) {
	f.Add(slices.Concat(
		flactest.SeekPoint{Sample: 1, Offset: 2, BlockSize: 3}.Bytes(),
		flactest.SeekPoint{Sample: flactest.Placeholder}.Bytes(), []byte{1, 2, 3},
	))

	f.Fuzz(func(t *testing.T, body []byte) {
		points := ParseSeekTable(body)

		assert.LessOrEqual(t, len(points), len(body)/18)

		for _, point := range points {
			assert.GreaterOrEqual(t, point.Sample, int64(0))
			assert.GreaterOrEqual(t, point.Offset, int64(0))
		}
	})
}
