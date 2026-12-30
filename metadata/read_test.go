// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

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
)

// pipe is a reader whose Seek method fails, like that of a pipe.
type pipe struct {
	// Reader is the source of the bytes.
	io.Reader
}

// Seek fails and moves nothing.
func (pipe) Seek(int64, int) (int64, error) {
	return 0, errors.ErrUnsupported
}

// greedReader records the size of the largest buffer it is asked to fill.
type greedReader struct {
	// Reader is the source of the bytes.
	io.Reader

	// largest is the size of the largest buffer in bytes.
	largest int
}

// Read reads from the source.
func (g *greedReader) Read(buffer []byte) (int, error) {
	g.largest = max(g.largest, len(buffer))

	return g.Reader.Read(buffer)
}

// Parts of streams that the tests share.
var (
	// infoBlock is a STREAMINFO block of stereo audio.
	infoBlock = flactest.Block{
		Type: flactest.TypeStreamInfo, Body: flactest.StreamInfo{Channels: 1, BitDepth: 15, SampleRate: 44100}.Bytes(),
	}
	// tagsBlock is a Vorbis comment block with one field.
	tagsBlock = flactest.Block{
		Type: flactest.TypeVorbisComment, Body: flactest.VorbisComment{Vendor: "v", Fields: []string{"A=1"}}.Bytes(),
	}
	// paddingBlock is a padding block.
	paddingBlock = flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 100)}
	// frontBlock is a picture block with a front cover.
	frontBlock = flactest.Block{Type: flactest.TypePicture, Body: flactest.Picture{Type: 3, Data: []byte{1, 2}}.Bytes()}
	// backBlock is a picture block with a back cover.
	backBlock = flactest.Block{Type: flactest.TypePicture, Body: flactest.Picture{Type: 4, Data: []byte{3}}.Bytes()}
	// frameHead is the header of a frame.
	frameHead = flactest.Header{
		BlockSize: flactest.BlockSize4096, SampleRate: flactest.SampleRate44100, Channels: flactest.Stereo,
		BitDepth: flactest.BitDepth16,
	}.Bytes()
	// brokenStream is a stream whose blocks lead into the audio.
	brokenStream = slices.Concat([]byte(flactest.Marker), infoBlock.Bytes(), frameHead)
)

// TestFindMarker checks where the marker of a stream is found, and where the search of a longer window
// starts again when it is not. A marker with anything but STREAMINFO after it does not count.
func TestFindMarker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		window string
		at     int
		found  bool
	}{
		{"", 0, false},
		{"fLaC\x00\x00\x00\x22", 0, true},
		{"ffLafLaC\x80\x00\x00\x22fLaC", 4, true},
		{"fLaC\x00\x00\x00\x00fLaC\x00\x00\x00\x22", 8, true},
		{"other fLaC\x00\x00\x00", 6, false},
		{"fLaC\x00\x00\x00\x00", 5, false},
		{"fLaC\x04\x00\x00\x22 other", 11, false},
		{"other bytes", 8, false},
		{"other fLa", 6, false},
		{"other fLf", 6, false},
		{"fL", 0, false},
	}

	for _, tt := range tests {
		at, found := FindMarker([]byte(tt.window))
		assert.Equal(t, tt.at, at, tt.window)
		assert.Equal(t, tt.found, found, tt.window)
	}
}

// TestReadReaders reads one stream through readers that seek, do not seek, fail to seek and return
// one byte at a time. Each must give the same blocks and stop at the first byte of the audio.
func TestReadReaders(t *testing.T) {
	t.Parallel()

	stream := append(flactest.Stream(infoBlock, paddingBlock, tagsBlock, frontBlock, backBlock, paddingBlock), "audio"...)

	for name, wrap := range map[string]func(io.Reader) io.Reader{
		"seeks":         func(r io.Reader) io.Reader { return r },
		"does not seek": func(r io.Reader) io.Reader { return io.MultiReader(r) },
		"fails to seek": func(r io.Reader) io.Reader { return pipe{Reader: r} },
		"one byte":      iotest.OneByteReader,
		"data with EOF": iotest.DataErrReader,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := wrap(bytes.NewReader(stream))
			blocks, err := Read(r)

			require.NoError(t, err)
			assert.Equal(t, 44100, blocks.StreamInfo.SampleRate)
			assert.Equal(t, "1", blocks.VorbisComment.Get("A"))
			require.Len(t, blocks.Pictures, 2)
			assert.Equal(t, PictureFrontCover, blocks.Pictures[0].Type)
			assert.Equal(t, PictureBackCover, blocks.Pictures[1].Type)
			assert.Nil(t, blocks.SeekTable)
			assert.Empty(t, blocks.Malformed)

			rest, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, "audio", string(rest))
		})
	}
}

// TestReadTypes checks that only blocks of the types asked for are read, and that the reader still
// ends at the audio.
func TestReadTypes(t *testing.T) {
	t.Parallel()

	r := bytes.NewReader(append(flactest.Stream(infoBlock, tagsBlock, frontBlock), "audio"...))
	blocks, err := Read(r, TypePicture, TypePadding)

	require.NoError(t, err)
	assert.Equal(t, Blocks{Pictures: []Picture{{Type: PictureFrontCover, Data: []byte{1, 2}}}}, blocks)
	assert.Equal(t, len("audio"), r.Len())
}

// TestReadTagsBeforeMarker covers ID3v2 tags before the marker, one of them with a footer.
func TestReadTagsBeforeMarker(t *testing.T) {
	t.Parallel()

	stream := slices.Concat(
		flactest.ID3v2{Body: 300}.Bytes(), flactest.ID3v2{Body: 5, Footer: true}.Bytes(), flactest.ID3v2{}.Bytes(),
		flactest.Stream(infoBlock),
	)

	blocks, err := Read(bytes.NewReader(stream))

	require.NoError(t, err)
	assert.Equal(t, 2, blocks.StreamInfo.Channels)
}

// TestReadNoMarker covers streams of other formats, streams too short for a marker and an ID3v2 tag
// with an invalid header.
func TestReadNoMarker(t *testing.T) {
	t.Parallel()

	for name, stream := range map[string][]byte{
		"empty":          nil,
		"short":          []byte("fLa"),
		"frame":          frameHead,
		"Ogg":            []byte("OggS\x00\x02"),
		"MP3 with ID3v2": append(flactest.ID3v2{Body: 20}.Bytes(), 0xff, 0xfb, 0x90, 0x64),
		"invalid ID3v2":  append([]byte("ID3\x04\x00\x00\xff\xff\xff\xff"), flactest.Stream(infoBlock)...),
	} {
		blocks, err := Read(bytes.NewReader(stream))

		require.ErrorIs(t, err, ErrNoMarker, name)
		assert.Equal(t, Blocks{Excess: blocks.Excess}, blocks, name)
	}
}

// TestReadRepeated checks that the first good block counts when a stream repeats one it can hold
// only once.
func TestReadRepeated(t *testing.T) {
	t.Parallel()

	second := flactest.Block{
		Type: flactest.TypeVorbisComment, Body: flactest.VorbisComment{Vendor: "w", Fields: []string{"B=2"}}.Bytes(),
	}
	broken := flactest.Block{Type: flactest.TypeVorbisComment, Body: []byte{0xff, 0, 0, 0}}

	blocks, err := Read(bytes.NewReader(flactest.Stream(broken, tagsBlock, second, broken)))

	require.NoError(t, err)
	assert.Equal(t, VorbisComment{Vendor: "v", Fields: []Field{{"A", "1"}}}, blocks.VorbisComment)
	assert.Equal(t, []Type{TypeVorbisComment}, blocks.Malformed)
}

// TestReadMalformedBlock checks that a block with damaged contents does not cost the blocks around
// it.
func TestReadMalformedBlock(t *testing.T) {
	t.Parallel()

	broken := flactest.Block{Type: flactest.TypePicture, Body: frontBlock.Body[:20]}
	reserved := flactest.Block{Type: 126, Body: []byte{1, 2, 3}}

	blocks, err := Read(bytes.NewReader(flactest.Stream(infoBlock, broken, reserved, backBlock, tagsBlock)))

	require.NoError(t, err)
	assert.Equal(t, 2, blocks.StreamInfo.Channels)
	assert.Equal(t, "1", blocks.VorbisComment.Get("A"))
	assert.Equal(t, []Picture{{Type: PictureBackCover, Data: []byte{3}}}, blocks.Pictures)
	assert.Equal(t, []Type{TypePicture}, blocks.Malformed)
}

// TestReadBrokenChain checks that a block size that leads into the audio ends the search with the
// blocks before it.
func TestReadBrokenChain(t *testing.T) {
	t.Parallel()

	blocks, err := Read(bytes.NewReader(brokenStream))

	require.ErrorIs(t, err, ErrMalformed)
	assert.Equal(t, 2, blocks.StreamInfo.Channels)
}

// TestReadCutShort cuts a stream at every byte, with and without seeking. Each cut keeps the blocks
// before it.
func TestReadCutShort(t *testing.T) {
	t.Parallel()

	tag := flactest.ID3v2{Body: 3}.Bytes()
	stream := slices.Concat(tag, flactest.Stream(infoBlock, paddingBlock, tagsBlock, paddingBlock))
	infoEnd := len(tag) + len(flactest.Marker) + len(infoBlock.Bytes())
	tagsEnd := infoEnd + len(paddingBlock.Bytes()) + len(tagsBlock.Bytes())

	for cut := range stream {
		for _, r := range []io.Reader{bytes.NewReader(stream[:cut]), iotest.HalfReader(bytes.NewReader(stream[:cut]))} {
			blocks, err := Read(r)

			if errors.Is(err, ErrNoMarker) {
				assert.Less(t, cut, len(tag)+len(flactest.Marker))
			} else {
				assert.ErrorIs(t, err, io.ErrUnexpectedEOF, "cut to %d bytes", cut)
			}

			assert.Equal(t, cut >= infoEnd, blocks.StreamInfo.Channels == 2, "cut to %d bytes", cut)
			assert.Equal(t, cut >= tagsEnd, blocks.VorbisComment.Get("A") == "1", "cut to %d bytes", cut)
		}
	}
}

// TestReadError fails the reader at every byte and checks that its error comes through.
func TestReadError(t *testing.T) {
	t.Parallel()

	stream := slices.Concat(flactest.ID3v2{Body: 3}.Bytes(), flactest.Stream(infoBlock, paddingBlock, tagsBlock))

	for cut := range stream {
		_, err := Read(io.MultiReader(bytes.NewReader(stream[:cut]), iotest.ErrReader(flactest.ErrBroken)))
		assert.ErrorIs(t, err, flactest.ErrBroken, "failed after %d bytes", cut)
	}
}

// TestReadBodySizes reads blocks as large as a buffer, one byte smaller and one byte larger. Each
// body must come back whole.
func TestReadBodySizes(t *testing.T) {
	t.Parallel()

	for _, size := range []int{4, 5, 4095, 4096, 4097, 16383, 16384, 16385, 100_000} {
		body := make([]byte, size)
		for at := range body {
			body[at] = byte(at % 251)
		}

		stream := flactest.Stream(flactest.Block{Type: flactest.TypeApplication, Body: body}, tagsBlock)

		blocks, err := Read(iotest.HalfReader(bytes.NewReader(stream)))

		require.NoError(t, err, "%d bytes", size)
		require.Len(t, blocks.Applications, 1, "%d bytes", size)
		assert.Equal(t, body[4:], blocks.Applications[0].Data, "%d bytes", size)
		assert.Equal(t, "1", blocks.VorbisComment.Get("A"), "%d bytes", size)
	}
}

// TestReadClaimedSize checks that a block that claims 16 MiB and holds 3 bytes allocates no buffer
// of the claimed size.
func TestReadClaimedSize(t *testing.T) {
	t.Parallel()

	stream := slices.Concat([]byte(flactest.Marker), []byte{0x80 | flactest.TypePicture, 0xff, 0xff, 0xff, 1, 2, 3})
	r := &greedReader{Reader: bytes.NewReader(stream)}
	_, err := Read(r)

	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.LessOrEqual(t, r.largest, 4096)
}

// TestReadExcess checks that Excess and the bytes left in the stream make up everything after the
// metadata, whatever ends it.
func TestReadExcess(t *testing.T) {
	t.Parallel()

	audio := slices.Concat(frameHead, make([]byte, 100))

	for name, tt := range map[string]struct {
		before []byte
		after  []byte
		want   error
	}{
		"last block":                    {flactest.Stream(infoBlock, paddingBlock), audio, nil},
		"no marker":                     {nil, audio, ErrNoMarker},
		"no marker after a tag":         {flactest.ID3v2{Body: 20, Footer: false}.Bytes(), audio, ErrNoMarker},
		"start of a tag":                {nil, append([]byte(id3Magic), audio...), ErrNoMarker},
		"end inside the marker":         {nil, []byte(flactest.Marker)[:3], ErrNoMarker},
		"last block that says it isn't": {slices.Concat([]byte(flactest.Marker), infoBlock.Bytes(), paddingBlock.Bytes()), audio, ErrMalformed},
		"page in the place of a block":  {slices.Concat([]byte(flactest.Marker), infoBlock.Bytes()), append([]byte("OggS"), audio...), ErrMalformed},
		"end inside a block header":     {slices.Concat([]byte(flactest.Marker), infoBlock.Bytes()), []byte{0, 0}, io.ErrUnexpectedEOF},
	} {
		stream := bytes.NewReader(slices.Concat(tt.before, tt.after))

		blocks, err := Read(stream)
		require.ErrorIs(t, err, tt.want, name)

		left, err := io.ReadAll(stream)
		require.NoError(t, err, name)
		assert.Equal(t, tt.after, slices.Concat(blocks.Excess, left), name)
	}
}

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

		for name, file := range map[string][]byte{
			"alone":                 whole,
			"after a tag":           append(flactest.ID3v2{Body: 9, Footer: true}.Bytes(), whole...),
			"with another stream":   append(slices.Clone(other), whole...),
			"with bytes in between": slices.Concat(pages[0], []byte("junk"), slices.Concat(pages[1:]...)),
		} {
			var got Blocks

			got, err = Read(iotest.HalfReader(bytes.NewReader(file)))
			require.NoError(t, err, name)
			assert.Equal(t, want, got, "%s, %d segments", name, segments)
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
