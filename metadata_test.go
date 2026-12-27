// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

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

// TestSourceHold checks which bytes stay unused while the metadata is read. Those are the ones from the first place on
// where a search for the audio stops, up to the size of the largest frame.
func TestSourceHold(t *testing.T) {
	t.Parallel()

	header, start := flactest.Noise(1, 2, 100, 16).Header(0).Bytes(), flactest.VariableInfo(44100, 2, 16)
	page := flactest.OggPacket(flactest.FLACSerial, flactest.OggFirst, "other")

	for name, tt := range map[string]struct {
		data []byte
		from int
		held landmark
	}{
		"a frame header":      {slices.Concat([]byte{1, 2, 0xff, 3, 0xff, 0xf8}, header, pattern(50), start, page), 6, landmarkHeader},
		"a marker":            {slices.Concat([]byte("other fLaC"), start, header, page), 10, landmarkMarker},
		"a page":              {slices.Concat([]byte("OggOgg"), page, header, start), 6, landmarkPage},
		"a start of a marker": {pattern(300), 297, landmarkNone},
	} {
		for _, reader := range []io.Reader{bytes.NewReader(tt.data), iotest.OneByteReader(bytes.NewReader(tt.data))} {
			input := newSource(reader)
			input.markers = 0

			got, err := io.ReadAll(input)
			require.NoError(t, err)
			assert.Equal(t, tt.data, got, name)
			assert.Equal(t, tt.data[tt.from:], input.buffer.Bytes(), name)
			assert.Equal(t, int64(tt.from), input.offset, name)
			assert.Equal(t, input.buffer.Len(), input.ahead, name)
			assert.Equal(t, tt.held, input.held, name)

			input.pass(1)
			assert.Equal(t, landmarkNone, input.held, "%s, which is used up", name)
		}
	}
}

// TestSourceHoldLimit checks that metadata ends once it has led over 16 MiB up to audio, and that every byte from the
// first header on is then still unused. Damage to some of the frames does not matter.
func TestSourceHoldLimit(t *testing.T) {
	t.Parallel()

	whole := flactest.Noise(1, 2, 4096, 16).Frame(0)
	broken := slices.Clone(whole)
	broken[4] ^= 1

	start := slices.Concat(whole[:20], whole, broken)
	frames := bytes.NewReader(append(start, bytes.Repeat(slices.Concat(whole, whole, broken), maxFrameSize/len(whole))...))
	audio := newSource(frames)

	count, err := io.Copy(io.Discard, audio)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, int64(maxFrameSize))
	assert.Positive(t, frames.Len())
	assert.Zero(t, audio.offset)
	assert.True(t, bytes.HasPrefix(audio.buffer.Bytes(), start))
}

// TestSourceHoldChance checks that metadata goes on when no audio follows what it holds, and that the bytes do not stay
// for ever. The last ones stay, since the audio can have started there.
func TestSourceHoldChance(t *testing.T) {
	t.Parallel()

	zeros := flactest.ReaderFunc(func(buffer []byte) (int, error) {
		count := min(len(buffer), readSize)
		clear(buffer[:count])

		return count, nil
	})
	whole := flactest.Noise(1, 2, 100, 16).Frame(0)

	for name, start := range map[string][]byte{
		"a header": whole[:20],
		"frames":   bytes.Repeat(whole, 3),
		"a marker": flactest.VariableInfo(44100, 2, 16),
		"a page":   flactest.OggPacket(flactest.FLACSerial, flactest.OggFirst, "other"),
	} {
		input := newSource(io.MultiReader(bytes.NewReader(start), zeros))
		input.markers = 0

		_, err := io.CopyN(io.Discard, input, 3*maxFrameSize)
		require.NoError(t, err, name)
		assert.Less(t, input.buffer.Len(), maxFrameSize, name)
	}

	late := io.MultiReader(bytes.NewReader(whole[:20]), io.LimitReader(zeros, maxFrameSize-1000), bytes.NewReader(whole), zeros)
	input := newSource(late)

	_, err := io.CopyN(io.Discard, input, maxFrameSize+2*readSize)
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(input.buffer.Bytes(), whole))
}

// TestSourceHoldNothing checks that the marker of the stream itself does not keep the metadata after it in memory. Nor
// does the first page of an Ogg stream, when the wrong size of a tag leads over it to the second one.
func TestSourceHoldNothing(t *testing.T) {
	t.Parallel()

	head := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 10*readSize), Last: true})
	tag := flactest.ID3v2{Body: 100, Footer: false}.Bytes()
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head)

	wrong := flactest.ID3v2{Body: 100 + len(pages[0]), Footer: false}.Bytes()[:len(tag)]

	for name, data := range map[string][]byte{
		"native":    slices.Concat(tag, head),
		"ogg":       append(tag, slices.Concat(pages...)...),
		"wrong tag": append(wrong, slices.Concat(pages...)...),
	} {
		input := newSource(iotest.OneByteReader(bytes.NewReader(data)))
		input.markers = 0

		_, err := metadata.Read(input, metadata.TypeStreamInfo)
		require.NoError(t, err, name)
		assert.Equal(t, int64(timeline.Unknown), input.markers, name)
		assert.LessOrEqual(t, input.buffer.Len(), readSize, name)
	}
}

// TestOpenLongMetadata checks a stream whose metadata goes on for more than 16 MiB after bytes in it that read as a
// frame header by chance. Nothing in it is damaged, so nothing counts as passed over.
func TestOpenLongMetadata(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(24, 2, 3, 64)
	body := make([]byte, maxFrameSize)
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
	rest := make([]byte, maxFrameSize)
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
	body := make([]byte, maxFrameSize)
	head := flactest.VariableInfo(768000, 2, 15, flactest.Block{Type: flactest.TypePicture, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePadding, Body: body, Last: true})

	for _, size := range []int{100, maxFrameSize + 500, 3 * maxFrameSize} {
		for _, held := range [][]byte{nil, flactest.Noise(1, 2, 100, 16).Frame(0)[:20]} {
			tag := flactest.ID3v2{Body: size, Footer: false}.Bytes()[:110]
			copy(tag[50:], held)

			for _, decoder := range openBoth(t, slices.Concat(tag, head, made.From(0))) {
				assert.Equal(t, made.Samples, play(t, decoder).samples, "%+v", size)
			}
		}
	}
}

// TestSourceHoldsAudio checks that a whole frame counts wherever it starts, but only with a header after it. A page
// counts until the source is inside an Ogg stream.
func TestSourceHoldsAudio(t *testing.T) {
	t.Parallel()

	made := flactest.Noise(1, 2, 100, 16)
	whole, header := made.Frame(0), made.Header(0).Bytes()
	page := flactest.OggPacket(flactest.FLACSerial, flactest.OggFirst, "other")
	input := newSource(bytes.NewReader(nil))

	assert.True(t, input.holdsAudio(append(slices.Clone(whole), header...)))
	assert.True(t, input.holdsAudio(slices.Concat([]byte("other"), header, flactest.Damaged(whole), whole, header)))
	assert.True(t, input.holdsAudio(append([]byte("other"), page...)))
	assert.False(t, input.holdsAudio(whole))
	assert.False(t, input.holdsAudio(append(flactest.Damaged(whole), header...)))

	input.Unwrap(nil)
	assert.False(t, input.holdsAudio(page))
	assert.True(t, input.holdsAudio(append(whole, header...)))
}

// TestSourceHoldsStart checks which streams count as led over by the metadata read so far. Those are the ones whose own
// metadata reaches the last bytes, wherever their marker is.
func TestSourceHoldsStart(t *testing.T) {
	t.Parallel()

	const latest = 100

	start := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 300), Last: true})

	for name, tt := range map[string]struct {
		data []byte
		want bool
	}{
		"metadata that goes on":      {start[:200], true},
		"metadata after other bytes": {append(pattern(500), start[:200]...), true},
		"metadata that ends late":    {append(slices.Clone(start), pattern(latest-1)...), true},
		"metadata that ends early":   {append(slices.Clone(start), pattern(latest)...), false},
		"no metadata after a marker": {append([]byte(flactest.Marker), pattern(500)...), false},
		"no marker":                  {pattern(500), false},
	} {
		input := newSource(bytes.NewReader(nil))
		input.buffer.Write(tt.data)

		assert.False(t, input.holdsStart(latest), "%s, when the marker is found", name)

		input.markers = 0
		assert.Equal(t, tt.want, input.holdsStart(latest), name)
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
		flactest.Block{Type: flactest.TypePicture, Body: make([]byte, maxFrameSize), Last: true})

	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(pages...)))
	require.NoError(t, err)
	assert.Equal(t, made.Samples, play(t, decoder).samples)
	assert.Zero(t, decoder.Stats().Resyncs)
}
