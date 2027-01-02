// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestChainEmpty checks an Ogg file whose first FLAC stream has no audio. The next one plays, whatever comes
// between them.
func TestChainEmpty(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(1, 2, 3, 80)
	info := flactest.FixedInfo(80, 0)

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(
		flactest.FixedInfo(80, 0, comment), made.Frames...,
	)

	// The only page of the first stream has the flag for the last page. The others break off without it.
	ended := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info)[0]
	begun, tagged := pages[0], slices.Concat(pages[:2]...)

	// The flag for the last block does not make a stream complete, since the format asks for more metadata.
	bare := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info, made.Frames...)[0]

	song := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(info, made.Frames...)...)
	video := flactest.OggPacket(flactest.OtherSerial, flactest.OggFirst, "video")

	// first is the stream without audio.
	for name, first := range map[string][]byte{"ended": ended, "begun": begun, "bare": bare, "tagged": tagged} {
		// other is what comes between the two streams.
		for between, other := range map[string][]byte{
			"nothing": nil, "the stream again": first, "a video": video, "a damaged page": flactest.Damaged(video),
			"other bytes": []byte("other"), "a video and a damaged page": slices.Concat(video, flactest.Damaged(video)),
		} {
			t.Run(name+" and "+between, func(t *testing.T) {
				t.Parallel()

				data := slices.Concat(first, other, song)

				opened, err := flac.Open(t.Context(), bytes.NewReader(data))
				require.NoError(t, err)

				length, _ := opened.Len()
				assert.Equal(t, int64(len(made.Samples)/2), length)

				streamed, err := flac.OpenStream(t.Context(), bytes.NewBuffer(data))
				require.NoError(t, err)

				assertPlays(t, opened, made.Samples)
				assertPlays(t, streamed, made.Samples)

				require.NoError(t, opened.Seek(t.Context(), 0))
				assertPlays(t, opened, made.Samples)
			})
		}
	}
}

// TestChainEmptyBesideVideo checks an Ogg file whose FLAC stream ends with its first page, between the first pages of a
// video and of another stream. A frame in a later page of the video does not play.
func TestChainEmptyBesideVideo(t *testing.T) {
	t.Parallel()

	data := slices.Concat(
		flactest.OggPacket(flactest.OtherSerial, flactest.OggFirst, "video"),
		flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0))[0],
		flactest.OggPacket(flactest.LaterSerial, flactest.OggFirst, "text"), flactest.OggDecoy(0),
	)

	for _, decoder := range openBoth(t, data) {
		assertPlays(t, decoder, nil)
	}
}

// TestChainProperties checks an Ogg file whose first FLAC stream breaks off after its first page. The next one has
// another format and length, and its frames leave the bit depth to STREAMINFO. Its own STREAMINFO has to count for them.
func TestChainProperties(t *testing.T) {
	t.Parallel()

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	made := flactest.BareRecording(1, 3, 80)
	video := flactest.OggPacket(flactest.OtherSerial, flactest.OggFirst, "video")
	stream := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}

	// info is the metadata of the stream that breaks off.
	for name, info := range map[string][]byte{
		"lower bit depth":  flactest.VariableInfo(48000, 1, 14, comment),
		"higher bit depth": flactest.VariableInfo(48000, 6, 24, comment),
		"a length":         flactest.FixedInfo(80, 1<<20, comment),
	} {
		begun := stream.Pages(info)[0]

		// head is the metadata of the stream that plays.
		for after, head := range map[string][]byte{
			"tags": flactest.VariableInfo(44100, 2, 15, comment), "no tags": flactest.VariableInfo(44100, 2, 15),
		} {
			song := slices.Concat(
				flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(head, made.Frames...)...,
			)

			// other is what comes between the two streams.
			for between, other := range map[string][]byte{
				"nothing": nil, "the stream again": begun, "a video": video, "other bytes": []byte("other"),
			} {
				t.Run(name+", "+after+" and "+between, func(t *testing.T) {
					t.Parallel()

					data := slices.Concat(begun, other, song)

					opened, err := flac.Open(t.Context(), bytes.NewReader(data))
					require.NoError(t, err)

					streamed, err := flac.OpenStream(t.Context(), bytes.NewBuffer(data))
					require.NoError(t, err)

					for _, decoder := range []*flac.Decoder{opened, streamed} {
						stated, found := decoder.StreamInfo()
						assert.True(t, found)
						assert.Equal(t, 15, stated.BitDepth)
						assert.Zero(t, stated.Samples)
						assert.Equal(t, flac.Info{SampleRate: 44100, Channels: 2, BitDepth: 15}, decoder.Info())

						assertPlays(t, decoder, made.Samples)
					}

					require.NoError(t, opened.Seek(t.Context(), 100))
					assertPlays(t, opened, made.Samples[200:])
				})
			}
		}
	}
}

// TestChainRepeated checks an Ogg file whose first FLAC stream breaks off after its first page, many times over. The
// first frame of the next one is damaged. It gives silence, however many copies of that page come before it.
func TestChainRepeated(t *testing.T) {
	t.Parallel()

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	made := flactest.FixedRecording(1, 2, 4, 80)
	begun := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0, comment))[0]

	frames := slices.Clone(made.Frames)

	// The frame keeps its sync code, so its page still shows audio.
	frames[0] = slices.Clone(frames[0])
	frames[0][5] ^= 0xff

	song := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(
		flactest.FixedInfo(80, 0), frames...,
	)...)
	want := slices.Concat(make([]int32, len(made.Samples)/len(frames)), made.Samples[len(made.Samples)/len(frames):])

	for _, copies := range []int{1, 2, 30} {
		data := slices.Concat(bytes.Repeat(begun, copies), song)

		for _, decoder := range openBoth(t, data) {
			assertPlays(t, decoder, want)
		}
	}
}

// TestChainLater checks a FLAC stream that breaks off after its first page where the reader does not read metadata.
// That is after a whole song, or after other bytes at the start of the file. The STREAMINFO of the next one has to count,
// also when the first page of the broken one comes several times.
func TestChainLater(t *testing.T) {
	t.Parallel()

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	first, second := flactest.FixedRecording(1, 2, 4, 80), flactest.BareRecording(2, 4, 80)
	begun := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(
		flactest.VariableInfo(48000, 2, 24, comment),
	)[0]
	next := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(
		flactest.VariableInfo(44100, 2, 15, comment), second.Frames...,
	)...)
	song := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.OtherSerial}.Pages(
		flactest.FixedInfo(80, 320, comment), first.Frames...,
	)...)

	// before is what the file starts with, and copies is how often the first page of the broken stream comes. want
	// holds the samples that play before the next stream.
	for name, tt := range map[string]struct {
		before []byte
		copies int
		want   []int32
	}{
		"after a song": {song, 1, first.Samples}, "after a song, three times": {song, 3, first.Samples},
		"after other bytes": {[]byte("other"), 1, nil}, "after other bytes, twice": {[]byte("other"), 2, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(tt.before, bytes.Repeat(begun, tt.copies), next)

			for _, decoder := range openBoth(t, data) {
				if len(tt.want) > 0 {
					samples, err := flactest.ReadAll(decoder.Read, 100)
					require.Equal(t, flac.ErrFormatChanged, err)
					assert.Equal(t, tt.want, samples)
				}

				assertPlays(t, decoder, second.Samples)

				stated, _ := decoder.StreamInfo()
				assert.Equal(t, 15, stated.BitDepth)
			}
		})
	}
}

// TestChainGroup checks an Ogg file with two FLAC streams side by side. The first one plays, also when damage or other
// bytes lie between their first pages.
func TestChainGroup(t *testing.T) {
	t.Parallel()

	comment := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: nil}
	first, second := flactest.FixedRecording(1, 2, 6, 80), flactest.FixedRecording(2, 2, 6, 80)
	info := flactest.FixedInfo(80, 0, comment)
	pages := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info, first.Frames...)
	others := flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(info, second.Frames...)
	video := flactest.OggPacket(flactest.OtherSerial, flactest.OggFirst, "video")

	var rest []byte
	for at := 1; at < len(pages); at++ {
		rest = slices.Concat(rest, pages[at], others[at])
	}

	// between is what lies between the first pages of the two streams.
	for name, between := range map[string][]byte{
		"nothing": nil, "a video": video, "a damaged page": flactest.Damaged(video), "other bytes": []byte("other"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := slices.Concat(pages[0], between, others[0], rest)

			for _, decoder := range openBoth(t, data) {
				assertPlays(t, decoder, first.Samples)
			}
		})
	}
}

// assertPlays checks that a decoder gives certain samples and then ends.
//
// Parameters:
//   - t: the test.
//   - decoder: the decoder.
//   - want: the samples of all channels in turn.
func assertPlays(t *testing.T, decoder *flac.Decoder, want []int32) {
	t.Helper()

	samples, err := flactest.ReadAll(decoder.Read, 100)
	assert.Equal(t, io.EOF, err)
	assert.Equal(t, want, samples)
}

// openBoth opens a file with Open and OpenStream.
//
// Parameters:
//   - t: the test.
//   - data: the file.
//
// Returns:
//   - []*flac.Decoder: the two decoders.
func openBoth(t *testing.T, data []byte) []*flac.Decoder {
	t.Helper()

	opened, err := flac.Open(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	streamed, err := flac.OpenStream(t.Context(), bytes.NewBuffer(data))
	require.NoError(t, err)

	return []*flac.Decoder{opened, streamed}
}
