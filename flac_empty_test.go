// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestEmpty checks streams without audio before a whole one, at the start of a file and after a song. The
// STREAMINFO of the whole one has to count, since its frames leave the bit depth to it. The other streams end after their
// metadata or break off inside it, as a download does.
func TestEmpty(t *testing.T) {
	t.Parallel()

	tags := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: bytes.Repeat([]byte("tag"), 100)}
	info, head := flactest.VariableInfo(48000, 6, 24, tags), flactest.VariableInfo(44100, 2, 15, tags)
	made, before := flactest.BareRecording(1, 4, 80), flactest.FixedRecording(2, 2, 3, 80)

	// pages returns a stream in Ogg pages.
	pages := func(serial uint32, start []byte, frames ...[]byte) [][]byte {
		return flactest.OggStream{Segments: 1, Serial: serial}.Pages(start, frames...)
	}

	empty := pages(flactest.FLACSerial, info, []byte("no frame"))
	bare := pages(flactest.FLACSerial, flactest.VariableInfo(48000, 6, 24), []byte("no frame"))[0]
	paged := slices.Concat(pages(flactest.LaterSerial, head, made.Frames...)...)
	native := slices.Concat(head, made.From(0))

	songs := map[bool][]byte{
		true:  slices.Concat(pages(flactest.OtherSerial, flactest.FixedInfo(80, 0), before.Frames...)...),
		false: slices.Concat(flactest.FixedInfo(80, 0), before.From(0)),
	}

	// empty is what comes before the whole stream, and ogg reports whether the file is an Ogg one.
	for name, tt := range map[string]struct {
		empty []byte
		ogg   bool
	}{
		"native":                               {info, false},
		"native, three times":                  {bytes.Repeat(info, 3), false},
		"native, cut in the tags":              {info[:150], false},
		"native, cut twice":                    {slices.Concat(info[:150], info[:90]), false},
		"native and other bytes":               {append(slices.Clone(info), "other"...), false},
		"Ogg with all metadata":                {slices.Concat(empty[:3]...), true},
		"Ogg with a part of the tags":          {slices.Concat(empty[:2]...), true},
		"Ogg with a cut page of tags":          {slices.Concat(empty[0], empty[1][:100]), true},
		"Ogg with a later cut page of tags":    {slices.Concat(empty[0], empty[1], empty[2][:30]), true},
		"Ogg with nothing but STREAMINFO":      {bare, true},
		"Ogg with nothing but the first pages": {slices.Concat(empty[0], bare), true},
	} {
		// song is what comes before the streams without audio.
		for place, song := range map[string][]byte{"at the start": nil, "after a song": songs[tt.ogg]} {
			t.Run(name+", "+place, func(t *testing.T) {
				t.Parallel()

				next := native
				if tt.ogg {
					next = paged
				}

				for _, decoder := range openBoth(t, slices.Concat(song, tt.empty, next)) {
					if song != nil {
						samples, err := flactest.ReadAll(decoder.Read, 100)
						require.Equal(t, flac.ErrFormatChanged, err)
						assert.Equal(t, before.Samples, samples)
					}

					assertPlays(t, decoder, made.Samples)

					stated, _ := decoder.StreamInfo()
					assert.Equal(t, 15, stated.BitDepth)
					assert.Equal(t, 44100, stated.SampleRate)
				}
			})
		}
	}
}

// TestEmptyLength checks that a stream without audio leaves its length to itself. The next one ends without an error,
// and gives silence for its damaged first frame.
func TestEmptyLength(t *testing.T) {
	t.Parallel()

	tags := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: []byte("tags")}
	made := flactest.FixedRecording(1, 2, 4, 80)
	info, head := flactest.FixedInfo(80, 100000, tags), flactest.FixedInfo(80, 320, tags)

	frames := slices.Clone(made.Frames)

	// The frame keeps its sync code, so its page still shows audio.
	frames[0] = slices.Clone(frames[0])
	frames[0][5] ^= 0xff

	want := slices.Concat(make([]int32, 160), made.Samples[160:])
	first := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info, []byte("no frame"))
	next := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(head, frames...)...)

	// Each case has a file with both streams.
	for name, data := range map[string][]byte{
		"native":                      slices.Concat(info, head, slices.Concat(frames...)),
		"Ogg with all metadata":       slices.Concat(first[0], first[1], next),
		"Ogg with only a first page":  slices.Concat(first[0], next),
		"Ogg with a cut page of tags": slices.Concat(first[0], first[1][:20], next),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, decoder := range openBoth(t, data) {
				stated, _ := decoder.StreamInfo()
				assert.Equal(t, int64(320), stated.Samples)

				assertPlays(t, decoder, want)
			}
		})
	}
}

// TestEmptyInside checks streams whose metadata holds the start of another one. It is no stream of its own, also when
// damage makes the decoder search the metadata.
func TestEmptyInside(t *testing.T) {
	t.Parallel()

	made := flactest.BareRecording(1, 4, 80)
	inner := slices.Concat(flactest.VariableInfo(48000, 6, 24), []byte("other data"))
	info := flactest.VariableInfo(44100, 2, 15, flactest.Block{Type: flactest.TypeApplication, Last: false, Body: inner})

	// The size of the block is one byte too large, so the metadata leads into the first frame.
	wrong := slices.Clone(info)
	wrong[len(info)-len(inner)-1]++

	// start is the metadata of the stream.
	for name, start := range map[string][]byte{"valid": info, "a wrong size": wrong} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, decoder := range openBoth(t, slices.Concat(start, made.From(0))) {
				stated, _ := decoder.StreamInfo()
				assert.Equal(t, 15, stated.BitDepth)

				assertPlays(t, decoder, made.Samples)
			}
		})
	}
}

// TestEmptyInsideDamaged checks a stream whose metadata holds a whole other one, when its own first frame is damaged. The
// sync code of that frame shows where the metadata ends, so the other stream does not play. That also goes for a stream
// after a song.
func TestEmptyInsideDamaged(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(1, 2, 5, 80), flactest.BareRecording(5, 3, 80)
	inner := slices.Concat([]byte("song"), flactest.VariableInfo(48000, 2, 15), other.From(0))
	info := flactest.FixedInfo(80, 400, flactest.Block{Type: flactest.TypeApplication, Last: false, Body: inner})

	first := slices.Clone(made.Frames[0])
	first[5] ^= 0xff

	for _, decoder := range openBoth(t, slices.Concat(info, first, made.From(1))) {
		stated, _ := decoder.StreamInfo()
		assert.Equal(t, int64(400), stated.Samples)

		assertPlays(t, decoder, slices.Concat(make([]int32, 160), made.Samples[160:]))
	}

	song, bare := flactest.FixedRecording(2, 2, 3, 80), flactest.BareRecording(1, 5, 80)
	info = flactest.VariableInfo(44100, 2, 15, flactest.Block{
		Type: flactest.TypeApplication, Last: false,
		Body: slices.Concat([]byte("song"), flactest.VariableInfo(48000, 2, 24), other.From(0)),
	})

	first = slices.Clone(bare.Frames[0])
	first[5] ^= 0xff

	for _, decoder := range openBoth(t, slices.Concat(flactest.FixedInfo(80, 0), song.From(0), info, first, bare.From(1))) {
		samples, err := flactest.ReadAll(decoder.Read, 100)
		require.Equal(t, flac.ErrFormatChanged, err)
		assert.Equal(t, song.Samples, samples)

		assertPlays(t, decoder, bare.Samples[160:])

		stated, _ := decoder.StreamInfo()
		assert.Equal(t, 44100, stated.SampleRate)
	}
}

// TestEmptyJoined checks an Ogg stream that takes the place of one without audio and was joined midway. Its first frame
// is damaged. The bytes of its metadata are no lost audio, so they bring no silence.
func TestEmptyJoined(t *testing.T) {
	t.Parallel()

	info := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Last: false, Body: make([]byte, 60000)})
	made := flactest.FixedRecording(1, 2, 130, 80)
	begun := flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(info)[0]

	frames := slices.Clone(made.Frames[99:])
	frames[0] = slices.Clone(frames[0])
	frames[0][5] ^= 0xff

	next := slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(info, frames...)...)

	for _, before := range []string{"", "other bytes"} {
		for _, decoder := range openBoth(t, slices.Concat([]byte(before), begun, next)) {
			assertPlays(t, decoder, made.Samples[100*160:])
		}
	}
}

// TestEmptyBeforeInside checks an Ogg file whose first stream has no audio and whose third one has frames in its
// metadata. Those do not play, although the reader has gone past the metadata of the second one.
func TestEmptyBeforeInside(t *testing.T) {
	t.Parallel()

	second, third := flactest.FixedRecording(1, 2, 3, 80), flactest.FixedRecording(2, 2, 4, 80)
	tags := flactest.Block{Type: flactest.TypeVorbisComment, Last: false, Body: []byte("tags")}
	inner := flactest.Block{
		Type: flactest.TypeApplication, Last: false, Body: append([]byte("song"), flactest.FixedRecording(3, 2, 3, 80).From(0)...),
	}

	data := slices.Concat(
		flactest.OggStream{Segments: 1, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0, tags))[0],
		slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.LaterSerial}.Pages(
			flactest.FixedInfo(80, 0, tags), second.Frames...,
		)...),
		slices.Concat(flactest.OggStream{Segments: 1, Serial: flactest.OtherSerial}.Pages(
			flactest.FixedInfo(80, 0, inner), third.Frames...,
		)...),
	)

	for _, decoder := range openBoth(t, data) {
		assertPlays(t, decoder, slices.Concat(second.Samples, third.Samples))
	}
}
