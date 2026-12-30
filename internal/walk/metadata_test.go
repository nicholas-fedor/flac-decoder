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

// TestOpenLongMetadata checks a stream whose metadata goes on for more than 16 MiB after bytes in it that read as a
// frame header by chance. Nothing in it is damaged, so nothing counts as passed over.
func TestOpenLongMetadata(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(24, 2, 3, 64)
	body := make([]byte, flactest.MaxFrameSize)
	copy(body[100:], made.Frames[0][:20])

	head := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypePicture, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePadding, Body: body[200:], Last: true})

	for _, walker := range startBoth(t, append(head, made.From(0)...)) {
		got, err := flactest.ReadAll(walker.Read, 256)
		require.Equal(t, io.EOF, err)
		assert.Equal(t, made.Samples, got)
		assert.Zero(t, walker.Stats.Resyncs)
	}
}

// TestOpenLongMetadataPieces checks a stream whose metadata of 20 MiB ends where a read does. That read holds no audio
// yet. The metadata holds a whole frame, which must not play.
func TestOpenLongMetadataPieces(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(34, 2, 20, 64)
	head := flactest.Embedded(slices.Concat(made.Frames[0], make([]byte, 12<<20)), make([]byte, 8<<20))

	walker, err := startStream(t.Context(), io.MultiReader(bytes.NewReader(head), bytes.NewReader(made.From(0))))
	require.NoError(t, err)
	assert.Equal(t, made.Samples, play(walker).samples)
	assert.Zero(t, walker.Stats.Resyncs)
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

	// data is what comes before the audio.
	for name, data := range map[string][]byte{
		"frames in a block":   flactest.Embedded(other.From(0), rest),
		"a stream in a block": flactest.Embedded(native, rest),
		"pages in a block":    flactest.Embedded(wrapped, rest),
		"a cut stream":        flactest.Embedded(append(other.From(0), cut...), rest),
		"a stream in a tag":   append(tag, flactest.FixedInfo(64, 0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, append(data, made.From(0)...)) {
				got := play(walker)
				assert.Equal(t, made.Samples, got.samples)
				assert.Zero(t, got.stats.Resyncs)
			}
		})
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

			for _, walker := range startBoth(t, slices.Concat(tag, head, made.From(0))) {
				assert.Equal(t, made.Samples, play(walker).samples, "%+v", size)
			}
		}
	}
}

// TestOpenHiddenPage checks an Ogg stream whose first page is damaged at its start. The second page then comes where a
// metadata block would, and the walker must not read on for the megabytes that it would claim.
func TestOpenHiddenPage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(32, 2, 60, 1000)
	head := flactest.FixedInfo(1000, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})
	file := slices.Concat(flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)...)

	file[0] ^= 1

	stream := bytes.NewReader(file)

	walker, err := startStream(t.Context(), stream)
	require.NoError(t, err)
	assert.Greater(t, stream.Len(), len(file)/2)
	assert.Equal(t, made.Samples, play(walker).samples)
}

// TestOpenLongPages checks an Ogg file whose metadata holds whole frames, more of them 14 MiB later and then a picture of
// 16 MiB. The walker still follows the metadata to its end, so the frames inside it do not play.
func TestOpenLongPages(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(29, 2, 4, 64)
	other := flactest.FixedRecording(30, 2, 3, 64).From(0)
	body := slices.Concat([]byte("test"), other, make([]byte, 14<<20), other)

	head := flactest.FixedInfo(64, 0, flactest.Block{Type: flactest.TypeApplication, Body: body, Last: false},
		flactest.Block{Type: flactest.TypePicture, Body: make([]byte, flactest.MaxFrameSize), Last: true})

	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	walker, err := startFile(t.Context(), bytes.NewReader(slices.Concat(pages...)))
	require.NoError(t, err)
	assert.Equal(t, made.Samples, play(walker).samples)
	assert.Zero(t, walker.Stats.Resyncs)
}

// TestOpenWrongSize checks that a stream decodes from its first frame when a metadata block has a wrong
// size, and that STREAMINFO still gives what the frames leave out.
//
// The first four bytes after the first frame read as the header of a last block, which ends the
// metadata without an error. A last block with a wrong size does so too.
func TestOpenWrongSize(t *testing.T) {
	t.Parallel()

	const padding = 50

	made, last := flactest.BareRecording(18, 2, 64), []byte{0x80 | flactest.TypePadding, 0, 0, 0, 0}
	head, frames := made.Frames[0], slices.Concat(made.Frames[0], last, made.Frames[1])

	// size is what the block says, and last reports whether it says that it is the last one.
	tests := []struct {
		name string
		size int
		last bool
	}{
		{"past the end of the file", 1 << 16, false},
		{"into the first frame", padding + 1, false},
		{"to the second frame", padding + len(head) + len(last), false},
		{"to what reads as a block", padding + len(head), false},
		{"the last block, into the first header", padding + 3, true},
		{"the last block, into the first frame", padding + 40, true},
		{"the last block, too short", padding - 1, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := flactest.VariableInfo(768000, 2, 15)
			file[len(flactest.Marker)] = flactest.TypeStreamInfo

			block := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, padding), Last: tt.last}.Bytes()
			block[1], block[2], block[3] = byte(tt.size>>16), byte(tt.size>>8), byte(tt.size)

			walkers := startBoth(t, slices.Concat(file, block, frames))
			assert.Equal(t, walkers[1].Stats, walkers[0].Stats)

			for _, walker := range walkers {
				assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, walker.Info())

				got, err := flactest.ReadAll(walker.Read, 256)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, made.Samples, got)
				assert.Zero(t, walker.Stats.Silenced)
			}
		})
	}

	_, err := startFile(t.Context(), bytes.NewReader(flactest.VariableInfo(44100, 2, 16)[:20]))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestOpenWrongTag checks that a stream decodes from its first frame when an ID3v2 tag has a wrong size, and that
// STREAMINFO still gives what the frames leave out. The size can lead over the marker or the first page of the stream.
func TestOpenWrongTag(t *testing.T) {
	t.Parallel()

	const (
		body       = 100
		headerSize = 10
	)

	made := flactest.BareRecording(20, 20, 80)
	head := flactest.VariableInfo(768000, 2, 15, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 60), Last: true})
	pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	// Each case has the same stream in another container.
	for name, stream := range map[string][]byte{"native": append(head, made.From(0)...), "ogg": slices.Concat(pages...)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, size := range []int{
				0, body - 1, body + 1, body + 4, body + 60, body + 1000, body + len(stream), body + len(pages[0]),
				body + len(head) + len(made.Frames[0]) - len(flactest.Marker),
			} {
				tag := make([]byte, headerSize+body)
				copy(tag, flactest.ID3v2{Body: size, Footer: false}.Bytes()[:headerSize])

				for _, walker := range startBoth(t, slices.Concat(tag, stream)) {
					assert.Equal(t, Info{SampleRate: 768000, Channels: 2, BitDepth: 15}, walker.Info(), "a tag size of %d", size)

					got, err := flactest.ReadAll(walker.Read, 256)
					require.Equal(t, io.EOF, err)
					assert.Equal(t, made.Samples, got, "a tag size of %d", size)
					assert.Equal(t, Stats{Frames: 20, Resyncs: 0, Silenced: 0}, walker.Stats, "a tag size of %d", size)
				}
			}
		})
	}
}

// TestOggDamagedMetadata damages each byte before the audio. Every sample still plays.
func TestOggDamagedMetadata(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(205, 2, 6, 100)
	comment := flactest.VorbisComment{Vendor: "vendor", Fields: []string{"TITLE=Noise"}}.Bytes()
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(100, 0,
		flactest.Block{Type: flactest.TypeVorbisComment, Last: true, Body: comment}), made.Frames...)
	whole := slices.Concat(pages...)

	for at := range len(pages[0]) + len(pages[1]) {
		for _, change := range []byte{0x01, 0x80, 0xff} {
			file := slices.Clone(whole)
			file[at] ^= change

			for _, walker := range startBoth(t, file) {
				assert.True(t, slices.Equal(made.Samples, play(walker).samples), "byte %d changed by %#x", at, change)
			}
		}
	}
}

// TestSearchContinuedPage checks an Ogg stream where the page with the audio is damaged, so that it seems to go on with
// the metadata. A metadata block with a wrong size then leads over all of it.
func TestSearchContinuedPage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(31, 2, 6, 100)
	head := flactest.FixedInfo(100, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 30), Last: true})
	pages := flactest.OggStream{Segments: 255, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)

	pages[1][bytes.IndexByte(pages[1], 0x80|flactest.TypePadding)+1] = 1
	pages[2][5] |= flactest.OggContinued

	for _, walker := range startBoth(t, slices.Concat(pages...)) {
		assert.Equal(t, made.Samples, play(walker).samples)
	}
}

// TestStartSplice checks that the seek table names the start of a stream only when the frames do not show an earlier one.
func TestStartSplice(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(63, 2, 40, 80)
	metadata := flactest.FixedInfo(80, 0, flactest.SeekTable(flactest.SeekPoint{Sample: 9 * 80, Offset: 0, BlockSize: 80}))

	for number := range 3 {
		made.Frames[number] = flactest.Damaged(made.Frames[number])
	}

	clear(made.Samples[:3*2*80])

	for _, walker := range startBoth(t, append(slices.Clone(metadata), made.From(0)...)) {
		assert.Zero(t, walker.Index())
		assert.Equal(t, made.Samples, play(walker).samples)
	}

	// No frame shows that the stream starts there.
	for _, walker := range startBoth(t, metadata) {
		assert.Zero(t, walker.Index())
	}
}

// TestStartAfterDamage checks that damaged metadata does not count as lost audio.
func TestStartAfterDamage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(64, 2, 160, 80)
	cover := flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 100_000), Last: true}

	// Another block comes after the cover.
	start := flactest.FixedInfo(80, 0, cover)
	start[len(start)-len(cover.Bytes())] = flactest.TypePadding

	// Each case has the last block. Its type is not allowed, or its size leads past the end or into the audio.
	for name, block := range map[string][]byte{
		"a wrong type":        slices.Concat([]byte{0xff, 1, 0, 0}, make([]byte, 1<<16)),
		"a size past the end": {0x81, 0xff, 0xff, 0xff},
		"a size into audio":   {0x81, 0, 0, 200},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, walker := range startBoth(t, slices.Concat(start, block, made.From(120))) {
				first := walker.Index()
				assert.GreaterOrEqual(t, first, int64(120*80))

				got := play(walker)
				assert.True(t, slices.Equal(made.Samples[2*first:], got.samples))
				assert.Zero(t, got.stats.Silenced)
			}
		})
	}
}

// TestStartChanceHeader checks that bytes that only look like a frame header do not take the silence for the first
// frames away. They can lie in the metadata, or give another format.
func TestStartChanceHeader(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(67, 2, 60, size)
	header, other := slices.Clone(made.Frames[5][:20]), flactest.FixedRecording(68, 1, 20, size).Frames[15][:20]

	for number := range 20 {
		made.Frames[number][0] ^= 1
	}

	clear(made.Samples[:20*2*size])

	// Each case has the body of a block in the metadata and the bytes that replace some of the third frame.
	for name, tt := range map[string]struct{ body, planted []byte }{
		"in the metadata": {slices.Concat(make([]byte, 100), header, make([]byte, 1000)), nil},
		"another format":  {nil, other},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			frames := slices.Clone(made.Frames)
			frames[2] = slices.Concat(frames[2][:50], tt.planted, frames[2][50+len(tt.planted):])

			info := flactest.FixedInfo(size, 0, flactest.Block{Type: flactest.TypePadding, Body: tt.body, Last: true})

			for _, walker := range startBoth(t, slices.Concat(info, slices.Concat(frames...))) {
				assert.Zero(t, walker.Index())
				assert.True(t, slices.Equal(made.Samples, play(walker).samples))
			}
		})
	}
}

// TestStartBytesBetweenPages checks that bytes between the pages of the metadata do not count as lost audio when a file
// reads them again. The stream is joined inside a frame, so no header follows the metadata.
func TestStartBytesBetweenPages(t *testing.T) {
	t.Parallel()

	const first = 9

	made := flactest.FixedRecording(69, 2, 40, 80)
	info := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 3000), Last: true})
	rest := made.Frames[first-1][200:]

	pages := flactest.OggStream{Segments: 4, Serial: flactest.FLACSerial}.Pages(info, append([][]byte{rest}, made.Frames[first:]...)...)
	file := slices.Concat(pages[0], pages[1], make([]byte, 4000), slices.Concat(pages[2:]...))

	for _, walker := range startBoth(t, file) {
		assert.Equal(t, int64(first*80), walker.Index())
		assert.True(t, slices.Equal(made.Samples[first*2*80:], play(walker).samples))
	}
}
