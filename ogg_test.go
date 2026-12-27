// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestOgg checks that a stream decodes in Ogg as it does without, whatever the size of the pages, and that seeks
// lead to the same samples. The seek table that it has is wrong for an Ogg file.
func TestOgg(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(200, 2, 60, seekBlock)
	head := flactest.FixedInfo(seekBlock, 0, flactest.SeekTable(flactest.SeekPoint{
		Sample: 30 * seekBlock, Offset: uint64(len(made.Part(0, 30))), BlockSize: seekBlock,
	}))
	native := openBoth(t, append(slices.Clone(head), made.From(0)...))
	want := []outcome{play(t, native[0]), play(t, native[1])}

	assert.Len(t, native[1].seekTable, 1)

	for _, segments := range []int{1, 2, 17, 255} {
		t.Run(fmt.Sprintf("%d segments", segments), func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)...)

			decoders := openBoth(t, file)
			for at, decoder := range decoders {
				assert.Equal(t, want[at], play(t, decoder))
			}

			decoder := decoders[1]
			assert.Empty(t, decoder.seekTable)

			random := rand.New(rand.NewPCG(uint64(segments), 0))

			for range 100 {
				sample := random.Int64N(want[1].length + 1)

				require.NoError(t, decoder.Seek(t.Context(), sample))
				assert.Equal(t, sample, decoder.Position())

				got := make([]int32, 2*min(2*seekBlock, want[1].length-sample))

				read, err := decoder.Read(got)
				require.Len(t, got, read)
				require.True(t, err == nil || read == 0, "%v", err)
				assert.Equal(t, want[1].samples[2*sample:][:read], got)
				assert.Zero(t, decoder.Stats().Resyncs)
			}
		})
	}
}

// TestOggDamage damages the same bytes of a stream in Ogg and without. Both have to decode to the same samples, and
// count the same damage.
func TestOggDamage(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(201, 2, 30, seekBlock)
	head := flactest.FixedInfo(seekBlock, 30*seekBlock)
	native := append(slices.Clone(head), made.From(0)...)

	for _, segments := range []int{1, 4, 60} {
		t.Run(fmt.Sprintf("%d segments", segments), func(t *testing.T) {
			t.Parallel()

			pages := flactest.OggStream{Segments: segments, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
			places := flactest.OggPlaces(pages)
			require.Len(t, places, len(native))

			random := rand.New(rand.NewPCG(uint64(segments), 1))

			for range 60 {
				plain, wrapped := slices.Clone(native), slices.Concat(pages...)

				for range 1 + random.IntN(3) {
					at := len(head) + random.IntN(len(native)-len(head))
					change := byte(1 + random.IntN(255))

					plain[at] ^= change
					wrapped[places[at]] ^= change
				}

				want, got := openBoth(t, plain), openBoth(t, wrapped)
				for at := range want {
					assert.Equal(t, play(t, want[at]), play(t, got[at]))
				}

				length, _ := want[1].Len()
				sample := random.Int64N(length + 1)

				require.NoError(t, want[1].Seek(t.Context(), sample))
				require.NoError(t, got[1].Seek(t.Context(), sample))
				assert.Equal(t, play(t, want[1]), play(t, got[1]), "after a seek to %d", sample)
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

			for _, decoder := range openBoth(t, file) {
				assert.True(t, slices.Equal(made.Samples, play(t, decoder).samples), "byte %d changed by %#x", at, change)
			}
		}
	}
}

// TestOggJoined checks a stream that starts anywhere in an Ogg file, with nothing or with other bytes before it. It
// has to decode to what is left of the same stream without Ogg. Only a frame that goes on in the next page is lost
// when the first page has no start.
func TestOggJoined(t *testing.T) {
	t.Parallel()

	const size = 100

	made := flactest.FixedRecording(206, 2, 12, size)
	head := flactest.FixedInfo(size, 0)
	native := append(slices.Clone(head), made.From(0)...)
	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, made.Frames...)
	places := flactest.OggPlaces(pages)
	whole := slices.Concat(pages...)

	for start := 0; start < places[len(native)-900]; start += 19 {
		left, _ := slices.BinarySearch(places, start)

		for _, before := range []string{"", "junk"} {
			want := openBoth(t, slices.Concat([]byte(before), native[left:]))
			got := openBoth(t, slices.Concat([]byte(before), whole[start:]))

			for at := range want {
				wanted, played := play(t, want[at]), play(t, got[at])

				require.Equal(t, wanted.length, played.length, "from byte %d", start)

				lost := (len(wanted.samples) - len(played.samples)) / (2 * size)
				rest := wanted.samples[lost*2*size:]

				for frame := 0; frame < len(rest); frame += 2 * size {
					if !slices.Equal(rest[frame:frame+2*size], played.samples[frame:frame+2*size]) {
						lost++
					}
				}

				assert.LessOrEqual(t, lost, 1, "from byte %d", start)
			}
		}
	}
}

// TestOggStreams checks files with more than one stream. The FLAC stream is found among the others. When another
// one follows, the length and the seeks are those of the first one, and Read plays on. Either one can be a native one.
func TestOggStreams(t *testing.T) {
	t.Parallel()

	const size = 80

	first, later := flactest.FixedRecording(202, 2, 40, size), flactest.FixedRecording(203, 2, 30, size)
	head := flactest.FixedInfo(size, 0)
	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, first.Frames...)
	next := flactest.OggStream{Segments: 3, Serial: flactest.LaterSerial}.Pages(head, later.Frames...)
	other := [][]byte{flactest.OggDecoy(flactest.OggFirst), flactest.OggDecoy(0), flactest.OggDecoy(0)}
	native := func(made *flactest.Recording) [][]byte { return [][]byte{head, made.From(0)} }

	mixed := append(make([][]byte, 0, 2*len(pages)), other[0], pages[0])
	for _, page := range pages[1:] {
		mixed = append(mixed, page, other[1])
	}

	both := slices.Concat(first.Samples, later.Samples)

	for name, tt := range map[string]struct {
		pages [][]byte
		want  []int32
	}{
		"side by side":             {mixed, first.Samples},
		"after a tag":              {append([][]byte{flactest.ID3v2{Body: 50, Footer: false}.Bytes()}, pages...), first.Samples},
		"after another stream":     {slices.Concat(other, pages), first.Samples},
		"before another stream":    {slices.Concat(pages, other), first.Samples},
		"one after the other":      {slices.Concat(pages, next), both},
		"mixed, then one after it": {slices.Concat(mixed, next), both},
		"with another in between":  {slices.Concat(pages, other, next), both},
		"after a native one":       {slices.Concat(native(first), next), both},
		"before a native one":      {slices.Concat(pages, native(later)), both},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(tt.pages...)
			length := int64(len(first.Samples) / 2)

			decoders := openBoth(t, file)
			for _, decoder := range decoders {
				got := play(t, decoder)
				assert.Equal(t, io.EOF, got.end)
				assert.Equal(t, tt.want, got.samples)
				assert.Zero(t, got.stats.Silenced)
			}

			known, _ := decoders[1].Len()
			assert.Equal(t, length, known)

			for _, sample := range []int64{length, length - 1, length / 2, 0} {
				require.NoError(t, decoders[1].Seek(t.Context(), sample))
				assert.True(t, slices.Equal(tt.want[2*sample:], play(t, decoders[1]).samples), "after a seek to %d", sample)
			}
		})
	}

	_, err := Open(t.Context(), bytes.NewReader(append(flactest.OggDecoy(flactest.OggFirst), strings.Repeat("vorbis", 100)...)))
	require.ErrorIs(t, err, ErrNoStream)
}

// TestOggLen checks the length where the numbers of the frames do not show that another stream follows. A first link
// with no frames has no length.
func TestOggLen(t *testing.T) {
	t.Parallel()

	const size = 80

	head, last := flactest.FixedInfo(size, 0), flactest.FixedRecording(212, 2, 500, size)
	third := flactest.OggStream{Segments: 3, Serial: flactest.OtherSerial}.Pages(head, last.Frames[300:]...)

	for name, tt := range map[string]struct {
		before  [][]byte
		frames  int
		missing int
	}{
		"after a single frame":           {nil, 1, 0},
		"with numbers that go on":        {nil, 2, 3},
		"with numbers that go down to 5": {nil, 400, 5},
		"after a link with no frames": {
			flactest.OggStream{Segments: 3, Serial: flactest.OtherSerial}.Pages(head, make([]byte, 300)), 40, 0,
		},
	} {
		first := flactest.FixedRecording(211, 2, tt.frames, size)
		decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(
			tt.before, flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(head, first.Frames...),
			flactest.OggStream{Segments: 3, Serial: flactest.LaterSerial}.Pages(head, last.Frames[tt.missing:]...), third,
		)...)))
		require.NoError(t, err, name)

		length, _ := decoder.Len()
		assert.Equal(t, int64(tt.frames*size), length, name)

		for _, sample := range []int64{0, length - 1} {
			require.NoError(t, decoder.Seek(t.Context(), sample), name)

			got := play(t, decoder).samples
			assert.True(t, slices.Equal(first.Samples[2*sample:], got[:len(first.Samples)-2*int(sample)]), name)
			assert.True(t, slices.Equal(last.Samples[2*300*size:], got[len(got)-2*200*size:]), name)
		}
	}
}

// TestOggLinkDamage damages the first pages of either of two streams that follow each other, in a byte that no frame
// needs. The first audio page counts as well. Every sample of both still plays, and the length is that of the first.
// That needs an intact page of the first one, or the intact first page of the second one.
func TestOggLinkDamage(t *testing.T) {
	t.Parallel()

	const size = 80

	for _, frames := range []int{3, 400} {
		first, later := flactest.FixedRecording(215, 2, frames, size), flactest.FixedRecording(216, 2, 300, size)
		pages := flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, 0), first.Frames...)
		next := flactest.OggStream{Segments: 6, Serial: flactest.LaterSerial}.Pages(flactest.FixedInfo(size, 0), later.Frames...)

		for damage := range 1 << 6 {
			if frames == 3 && damage&0b11001 == 0b11001 {
				continue
			}

			for at, page := range slices.Concat(next[:2], next[50:51], pages[:min(3, len(pages))]) {
				page[6] = byte(damage >> at & 1)
			}

			for at, decoder := range openBoth(t, slices.Concat(slices.Concat(pages, next)...)) {
				got := play(t, decoder)
				assert.True(t, slices.Equal(slices.Concat(first.Samples, later.Samples), got.samples), "damage %#b", damage)
				assert.Equal(t, int64(at*frames*size), got.length, "damage %#b", damage)
			}
		}
	}
}

// TestOggLinkBoundary damages the end of a stream and the start of the next one at once, so that neither page is left.
// The second stream plays from its first intact page with audio, and the frame that the damage missed plays too.
func TestOggLinkBoundary(t *testing.T) {
	t.Parallel()

	first, later := flactest.FixedRecording(301, 2, 60, 80), flactest.FixedRecording(302, 2, 60, 80)
	head := flactest.FixedInfo(80, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: []byte{0}})
	pages := slices.Concat(flactest.OggStream{Segments: 6, Serial: flactest.FLACSerial}.Pages(head, first.Frames...)...)
	next := slices.Concat(flactest.OggStream{Segments: 6, Serial: flactest.LaterSerial}.Pages(head, later.Frames...)...)
	file := slices.Concat(pages, next)

	clear(file[len(pages)-20 : len(pages)+20])

	for at, decoder := range openBoth(t, file) {
		got := play(t, decoder)
		assert.Equal(t, int64(at*60*80), got.length)
		assert.Equal(t, int64(2*60-1), got.stats.Frames)
		assert.True(t, slices.Equal(later.Samples, got.samples[len(got.samples)-len(later.Samples):]))
	}
}

// TestOggLenRepeat checks that pages that come twice start no other stream, although the numbers start from 0 again.
func TestOggLenRepeat(t *testing.T) {
	t.Parallel()

	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(80, 0), flactest.FixedRecording(214, 2, 40, 80).Frames...)

	decoder, err := Open(t.Context(), bytes.NewReader(slices.Concat(slices.Concat(pages[:9], pages[1:])...)))
	require.NoError(t, err)

	length, _ := decoder.Len()
	assert.Equal(t, int64(40*80), length)
}

// TestOggErrors checks that reading goes on after a file has failed at any point of a seek.
func TestOggErrors(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(204, 2, 20, 100)
	pages := slices.Concat(flactest.OggStream{Segments: 5, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(100, 0), made.Frames...)...)
	target := int64(1505)

	for limit := range 40 {
		for _, seeks := range []bool{false, true} {
			file := &flactest.BrittleFile{Reader: bytes.NewReader(pages), Reads: math.MaxInt, Seeks: math.MaxInt}

			decoder, err := Open(t.Context(), file)
			require.NoError(t, err)

			if seeks {
				file.Seeks = limit
			} else {
				file.Reads = limit
			}

			err = decoder.Seek(t.Context(), target)
			if err != nil {
				require.ErrorIs(t, err, flactest.ErrBroken)
				assert.Zero(t, decoder.Position())
			}

			file.Reads, file.Seeks = math.MaxInt, math.MaxInt

			from := decoder.Position()

			assert.Equal(t, made.Samples[2*from:], play(t, decoder).samples)
		}
	}
}
