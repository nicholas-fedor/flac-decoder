// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOpenLongMetadata checks a stream whose metadata goes on for more than 16 MiB after bytes in it that read as a
// frame header by chance. Nothing in it is damaged, so nothing counts as passed over.
func TestOpenLongMetadata(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(24, 2, 3, 64)
	body := make([]byte, flactest.MaxFrameSize)
	copy(body[100:], made.Frames[0][:20])

	head := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypePicture, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePadding, Body: body[200:], Last: true})

	for _, decoder := range openBoth(t, append(head, made.From(0)...)) {
		got, err := readAll(t, decoder, 256)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, made.Samples, got)
		assert.Zero(t, decoder.Stats().Resyncs)
	}
}

// TestOpenLongMetadataPieces checks a stream whose metadata of 20 MiB ends where a read does. That read holds no audio
// yet. The metadata holds a whole frame, which must not play.
func TestOpenLongMetadataPieces(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(34, 2, 20, 64)
	head := flactest.Embedded(slices.Concat(made.Frames[0], make([]byte, 12<<20)), make([]byte, 8<<20))

	decoder, err := OpenStream(t.Context(), io.MultiReader(bytes.NewReader(head), bytes.NewReader(made.From(0))))
	require.NoError(t, err)
	assert.Equal(t, made.Samples, play(t, decoder).samples)
	assert.Zero(t, decoder.Stats().Resyncs)
}

// TestOpenEmbedded checks a valid stream with a whole other stream inside its metadata, which goes on for more than 16
// MiB after that. Only the audio after the metadata plays.
func TestOpenEmbedded(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(24, 2, 3, 64), flactest.FixedRecording(25, 2, 40, 64)
	native := append(flactest.FixedInfo(64, 0), other.From(0)...)
	wrapped := slices.Concat(flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(64, 0), other.Frames...)...)
	rest := make([]byte, flactest.MaxFrameSize)
	tag := flactest.ID3v2{Body: len(native) + len(rest), Footer: false}.Bytes()

	copy(tag[10:], native)

	// The bytes after this STREAMINFO read as blocks without an end.
	cut := append(flactest.VariableInfo(44100, 2, 16), 0)
	cut[4] &^= 0x80

	for name, data := range map[string][]byte{
		"frames in a block":   flactest.Embedded(other.From(0), rest),
		"a stream in a block": flactest.Embedded(native, rest),
		"pages in a block":    flactest.Embedded(wrapped, rest),
		"a cut stream":        flactest.Embedded(append(other.From(0), cut...), rest),
		"a stream in a tag":   append(tag, flactest.FixedInfo(64, 0)...),
	} {
		for _, decoder := range openBoth(t, append(data, made.From(0)...)) {
			got := play(t, decoder)
			assert.Equal(t, made.Samples, got.samples, name)
			assert.Zero(t, got.stats.Resyncs, name)
		}
	}
}

// TestOpenLongTag checks a tag whose wrong size leads over the marker of a stream and into 32 MiB of metadata. The
// frames need STREAMINFO, so the marker must not be given up, also when the tag holds a frame header by chance.
func TestOpenLongTag(t *testing.T) {
	t.Parallel()

	made := flactest.BareRecording(26, 5, 80)
	body := make([]byte, flactest.MaxFrameSize)
	head := flactest.VariableInfo(768000, 2, 15, flactest.Block{Type: flactest.TypePicture, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePadding, Body: body, Last: true})

	for _, size := range []int{100, flactest.MaxFrameSize + 500, 3 * flactest.MaxFrameSize} {
		for _, held := range [][]byte{nil, flactest.Noise(1, 2, 100, 16).Frame(0)[:20]} {
			tag := flactest.ID3v2{Body: size, Footer: false}.Bytes()[:110]
			copy(tag[50:], held)

			for _, decoder := range openBoth(t, slices.Concat(tag, head, made.From(0))) {
				assert.Equal(t, made.Samples, play(t, decoder).samples, "%+v", size)
			}
		}
	}
}

// TestOpenHiddenPage checks an Ogg stream whose first page is damaged at its start. The second page then comes where a
// metadata block would, and OpenStream must not read on for the megabytes that it would claim.
func TestOpenHiddenPage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(32, 2, 60, 1000)
	head := flactest.FixedInfo(1000, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})
	file := slices.Concat(flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)...)

	file[0] ^= 1

	stream := bytes.NewReader(file)

	decoder, err := OpenStream(t.Context(), stream)
	require.NoError(t, err)
	assert.Greater(t, stream.Len(), len(file)/2)
	assert.Equal(t, made.Samples, play(t, decoder).samples)
}

// TestOpenLongPages checks an Ogg file whose metadata holds whole frames, more of them 14 MiB later and then a picture of
// 16 MiB. Open still follows the metadata to its end, so the frames inside it do not play.
func TestOpenLongPages(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 4, 64)
	other := flactest.FixedRecording(30, 2, 3, 64).From(0)
	body := slices.Concat([]byte("test"), other, make([]byte, 14<<20), other)

	head := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypeApplication, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePicture, Body: make([]byte, flactest.MaxFrameSize), Last: true})

	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(pages...)))
	require.NoError(t, err)
	assert.Equal(t, made.Samples, play(t, decoder).samples)
	assert.Zero(t, decoder.Stats().Resyncs)
}
