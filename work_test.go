// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestWorkAllow checks how much work searches can do. It is four times the size of the file and 16 MiB more. Work
// before that does not count.
func TestWorkAllow(t *testing.T) {
	t.Parallel()

	const before, size = 1000, 100 << 20

	var made work

	made.done = before
	made.allow(size)

	made.done += 4*size + 16<<20 - 1
	assert.False(t, made.spent())

	made.done++
	assert.True(t, made.spent())
}

// TestWorkUnknownSize checks a seek between foreign frames in a file that gives a size far above its own. The limit of
// the work must not overflow, since the seek then goes to a wrong sample. Open learns the real size from the end
// of the file.
func TestWorkUnknownSize(t *testing.T) {
	t.Parallel()

	made, audio := strays{1500, 200, 40, 1040, partBlock}.parts()
	file := bytes.NewReader(slices.Concat(fixedInfo(partBlock, 0), slices.Concat(audio...)))

	for _, size := range []int64{file.Size(), 1 << 40, 1 << 61, math.MaxInt64} {
		decoder, err := Open(t.Context(), io.NewSectionReader(file, 0, size))
		require.NoError(t, err)

		requireAt(t, decoder, made, 266*partBlock+9, "")
		assert.Greater(t, decoder.source.work.allowed, 4*file.Size()+16<<20, "size %d", size)
		assert.Equal(t, file.Size(), decoder.source.input.size, "size %d", size)
	}
}

// TestWorkFailed checks that only the bytes at hand count for a frame that fails. The frame before it is long. Each
// byte counts once more when the search passes over it, and so do the samples that the header gives.
func TestWorkFailed(t *testing.T) {
	t.Parallel()

	const samples = 65535

	// Without STREAMINFO, nothing gives the bit depth of these.
	bare := longHeader(1)
	bare.BitDepth = 0

	for name, tt := range map[string]struct {
		failed []byte
		count  int
	}{
		"no bit depth": {bytes.Repeat(bare.Bytes(), 10), 10},
		"cut":          {append(falseHeader(1), 1, 1, 1), 1},
	} {
		file := slices.Concat(noise(217, 2, 4000, 16).frame(0), tt.failed)

		decoder, err := OpenStream(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)

		before := decoder.source.work.done

		require.NoError(t, decoder.nextFrame(t.Context(), unknown))
		assert.Equal(t, int64(tt.count*samples+2*len(tt.failed)), decoder.source.work.done-before, name)
	}
}

// TestLenLongGap checks that Open reads a long gap only a few times, however many stretches have frames that are
// missing there. It could otherwise read the file hundreds of times. In an Ogg file, the gap lies between two pages. It
// can also hold those of another stream.
func TestLenLongGap(t *testing.T) {
	t.Parallel()

	const size, repeats = 80, 110

	made := fixedStream(216, 2, 300, size).frames
	gap := make([]byte, 4<<20)

	// The pages of another Ogg stream are no bytes of the first one, but Open reads them too.
	others := flactest.OggStream{Segments: 255, Serial: otherSerial}.Pages(fixedInfo(size, 0), slices.Repeat([][]byte{gap[:60000]}, 70)...)
	starts := make([][]byte, 0, repeats*(20+repeats))

	for at := range repeats {
		starts = append(starts, made[:20+at]...)
	}

	for name, audio := range map[string]struct{ before, after [][]byte }{
		"repeats": {made[:5], slices.Concat(made[7:20], slices.Repeat(made[5:6], repeats))},
		"starts":  {made[:8], slices.Concat(made[200:210], starts)},
		// The first frames after the number 0 are those that the first stretch has after the gap.
		"starts, far": {made[8:16], slices.Concat(made[200:210], slices.Repeat(slices.Concat(made[:1], made[16:24]), repeats))},
	} {
		for _, total := range []uint64{0, 800} {
			info := fixedInfo(size, total*size)

			// Each frame has a page of its own.
			pages := flactest.OggStream{Segments: 2, Serial: flacSerial}.Pages(info, slices.Concat(audio.before, audio.after)...)

			for kind, file := range map[string][]byte{
				"native": slices.Concat(info, slices.Concat(audio.before...), gap, slices.Concat(audio.after...)),
				"ogg":    slices.Concat(slices.Insert(slices.Clone(pages), 1+len(audio.before), gap)...),
				"pages":  slices.Concat(slices.Insert(pages, 1+len(audio.before), others[1:]...)...),
			} {
				assert.Less(t, readsOf(t, file, readSize), 24*len(file)/readSize, "%s, %s, with a length of %d", name, kind, total)
			}
		}
	}
}

// TestLenManySamples checks that Open decodes only a limited number of samples to compare frames. A frame of a few
// bytes can hold half a million. It could otherwise go through this file hundreds of times, which takes seconds.
func TestLenManySamples(t *testing.T) {
	t.Parallel()

	const frames, starts = 40, 100

	audio := make([][]byte, 0, frames*(1+starts))

	for number := range uint64(frames) {
		// Each channel is silent.
		audio = append(audio, longHeader(number).Frame(make([]byte, 8*3)))
	}

	again := slices.Clone(audio)
	for at := maxCompared; at < frames; at++ {
		again[at] = damaged(again[at])
	}

	file := slices.Concat(streamInfo(44100, 8, 16), slices.Concat(audio...), bytes.Repeat(slices.Concat(again...), starts))

	assert.Less(t, readsOf(t, file, readSize), 100)
}

// TestLenLongVideo checks that Open goes over a long video only a few times, however many stretches have a frame that
// is missing. A false header is in its place, and the audio ends before that frame does. The video lies after the
// audio, or between two parts of it. Open could otherwise read it more than a hundred times.
func TestLenLongVideo(t *testing.T) {
	t.Parallel()

	const size, repeats = 80, 110

	made := fixedStream(216, 2, 300, size).frames
	hole := slices.Concat(falseHeader(5), slices.Concat(made[5:7]...))
	audio := slices.Concat(made[:5], [][]byte{hole}, made[7:20], slices.Repeat(made[5:6], repeats))
	video := bytes.Repeat(flactest.OggPacket(otherSerial, 0, strings.Repeat("o", 65_025)), 70)

	for _, total := range []uint64{0, 900} {
		pages := flactest.OggStream{Segments: 2, Serial: flacSerial}.Pages(fixedInfo(size, total*size), audio...)
		// The last page is missing, so nothing shows that the stream has ended before the video.
		pages = pages[:len(pages)-1]

		for _, at := range []int{60, len(pages)} {
			file := slices.Concat(
				otherPage(flactest.OggFirst), slices.Concat(pages[:at]...), video, slices.Concat(pages[at:]...),
			)

			assert.Less(t, readsOf(t, file, readSize), 24*len(file)/readSize, "page %d, with a length of %d", at, total)
		}
	}
}

// TestLenLongFrame checks that Open reads a frame of 1 MB that fails only a few times, although all later frames lie
// inside it. More than a hundred of them repeat one that is missing, so Open comes to the long frame for each.
func TestLenLongFrame(t *testing.T) {
	t.Parallel()

	const size, repeats, channel = 80, 110, 65535 * 2

	made := fixedStream(216, 2, 300, size).frames
	inside := slices.Concat(
		make([]byte, len(made[5])+len(made[6])), slices.Concat(made[7:20]...), bytes.Repeat(made[5], repeats),
	)

	// Each channel starts with a byte for its type. The first one holds the later frames.
	first := slices.Concat([]byte{flactest.Verbatim << 1}, inside, make([]byte, channel-len(inside)))
	others := bytes.Repeat(slices.Concat([]byte{flactest.Verbatim << 1}, make([]byte, channel)), 7)

	for _, total := range []uint64{0, 900} {
		// The two bytes at the end are a wrong CRC.
		file := slices.Concat(
			fixedInfo(size, total*size), slices.Concat(made[:5]...), longHeader(5).Bytes(), first, others, []byte("no"),
		)

		assert.Less(t, readsOf(t, file, readSize), 50*len(file)/readSize, "with a length of %d", total)
	}
}

// TestLenFalseHeaders checks that the first look of Open for the end of the stream does only a limited amount of work,
// also when the file gives a size far above its own. The look goes from frame to frame near both ends of the file and
// where the numbers go down. A false header comes before each frame there, for a frame of about 1 MB.
func TestLenFalseHeaders(t *testing.T) {
	t.Parallel()

	const size, frames = 16, 1400

	made := fixedStream(5, 1, 2*frames, size).frames
	hidden := make([][]byte, 0, len(made))

	for number, each := range made {
		hidden = append(hidden, append(falseHeader(uint64(number)), each...))
	}

	// The last false frame needs these bytes. Each of them can be the type of a channel too.
	rest := bytes.Repeat([]byte{flactest.Verbatim << 1}, 1_200_000)

	for name, audio := range map[string][][]byte{
		"at the ends":        hidden,
		"where they go down": slices.Concat(made[:frames], hidden[frames:], made),
	} {
		file := slices.Concat(fixedInfo(size, 0), slices.Concat(audio...), rest)

		// The look and the searches after it can each reach the limit once. The rest is for the work that has none.
		most := 4 * int64(4*len(file)+16<<20)

		for _, claimed := range []int64{int64(len(file)), 1 << 40} {
			decoder, err := Open(t.Context(), io.NewSectionReader(bytes.NewReader(file), 0, claimed))
			require.NoError(t, err)

			assert.Less(t, decoder.source.work.done, most, "%s, with a size of %d", name, claimed)
		}
	}
}

// TestLenLooseBytes checks that Open does not read the file again for each frame that it checks when other bytes lie
// between the frames.
func TestLenLooseBytes(t *testing.T) {
	t.Parallel()

	const size, frames = 80, 6000

	quiet := audio{channels: [][]int64{make([]int64, size)}, layout: 0, bitDepth: 16}
	loose := make([][]byte, 0, frames)

	for number := range uint64(frames) {
		// The frames are as short as they can be, so many of them lie near the ends of the file.
		header := quiet.header(number)

		header.BlockSize, header.Stored = flactest.BlockSize8, []byte{size - 1}

		loose = append(loose, append(header.Frame(make([]byte, 3)), 'o'))
	}

	info := streamInfo(44100, 1, 16)

	for name, file := range map[string][]byte{
		"native": slices.Concat(info, slices.Concat(loose...)),
		"ogg":    slices.Concat(flactest.OggStream{Segments: 20, Serial: flacSerial}.Pages(info, loose...)...),
	} {
		assert.Less(t, readsOf(t, file, readSize), 100, name)
	}
}

// TestSeekLongVideo checks a seek that has to compare frames where a video follows that is far longer than the audio.
// The last byte of the audio can start a frame header, so the search for the next one goes over the whole video.
func TestSeekLongVideo(t *testing.T) {
	t.Parallel()

	made, audio := strays{1500, 200, 40, 1040, partBlock}.parts()
	for !bytes.HasSuffix(audio[len(audio)-1], []byte{0xff}) {
		audio = audio[:len(audio)-1]
	}

	video := bytes.Repeat(flactest.OggPacket(otherSerial, 0, strings.Repeat("o", 65_025)), 280)
	alone := slices.Concat(film(func(int, int) int { return 0 }, 0, audio), video)
	next := slices.Concat(flactest.OggStream{Segments: 20, Serial: laterSerial}.Pages(fixedInfo(partBlock, 0), audio[:10]...)...)

	for name, file := range map[string][]byte{"alone": alone, "before another stream": slices.Concat(alone, next)} {
		decoder, err := Open(t.Context(), bytes.NewReader(file))
		require.NoError(t, err)
		require.Empty(t, decoder.parts, "Open has not met the foreign frames")

		for _, number := range []int64{266, 100, 700, 250} {
			requireAt(t, decoder, made, number*partBlock+9, name)
		}

		require.NotEmpty(t, decoder.parts, "a seek has")
	}
}

// longHeader returns the header of a frame of 65,535 samples in 8 channels, the most that a frame can hold.
func longHeader(number uint64) flactest.Header {
	return flactest.Header{
		Stored: []byte{0xff, 0xfe}, Number: number, BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRate44100,
		Channels: 7, BitDepth: flactest.BitDepth16, Variable: false,
	}
}

// falseHeader returns such a header with the byte after it, which gives the type of the first channel. The rest of the
// frame is missing.
func falseHeader(number uint64) []byte {
	return append(longHeader(number).Bytes(), flactest.Verbatim<<1)
}
