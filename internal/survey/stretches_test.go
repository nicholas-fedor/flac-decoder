// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
)

// TestInspectVideo checks that a stretch takes up the bytes of its frames, whatever lies beside them.
func TestInspectVideo(t *testing.T) {
	t.Parallel()

	made, other := flactest.FixedRecording(305, 2, 100, partBlock).Frames, flactest.FixedRecording(306, 2, 200, partBlock).Frames
	file := flactest.OggVideo(flactest.FixedInfo(partBlock, 0), func(int, int) int { return 3000 }, slices.Concat(made[:50], other[120:127], made[50:]))

	walker, err := openFile(t.Context(), bytes.NewReader(file))
	require.NoError(t, err)

	found, err := explorer{walk: walker}.inspect(t.Context())
	require.NoError(t, err)
	require.Len(t, found.stretches, 3)

	// No header comes after the last frame of the file to show where it ends, so the last stretch leaves it out.
	for at, frames := range []int64{50, 7, 49} {
		assert.Equal(t, frames*int64(len(made[0])), found.stretches[at].bytes(), "%+v", at)
	}
}

// TestStretches checks where stretches start and end, and what their numbers count. The silence for damaged frames counts
// only where the numbers go down.
func TestStretches(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(181, 2, 60, size)
	part := made.Part

	// lost returns a frame of which nothing is left, and the damaged one after it.
	lost := func(at int) []byte {
		return append(make([]byte, len(made.Frames[at])), flactest.Damaged(made.Frames[at+1])...)
	}

	// Two foreign frames, whose numbers count samples.
	counted := append(flactest.Noise(182, 2, size, 16).Frame(900*size), flactest.Noise(183, 2, size, 16).Frame(901*size)...)

	audio := slices.Concat(part(0, 20), lost(20), part(5, 10), lost(10), part(30, 31), counted, part(30, 31), part(2, 4))

	walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(size, 0), audio...)))
	require.NoError(t, err)

	walker.Position.Limit = timeline.Nowhere()

	found, err := explorer{walk: walker}.stretches(t.Context())
	require.NoError(t, err)

	got := make([][3]int64, 0, 6)
	for _, each := range found.stretches {
		got = append(got, [3]int64{each.first.Sample / size, each.end.Sample / size, int64(each.step)})
	}

	want := [][3]int64{{0, 22, size}, {5, 10, size}, {30, 31, size}, {900, 902, 1}, {30, 31, size}, {2, 4, size}}
	assert.Equal(t, want, got)
}

// TestInspectCrowded checks what is left of the stretches after the last comparison. Numbers that count something else
// need none.
func TestInspectCrowded(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(176, 2, 600, 80).Frames
	samples := [][]byte{flactest.Noise(1, 2, 80, 16).Frame(9000), flactest.Noise(2, 2, 80, 16).Frame(9080), flactest.Noise(3, 2, 80, 16).Frame(9160)}

	// Each of these frames is a stretch, and the foreign ones after them have the numbers of them all.
	apart := make([][]byte, 0, 130)
	for at := range cap(apart) {
		apart = append(apart, made[4*at])
	}

	across := slices.Concat(apart, flactest.FixedRecording(178, 2, 600, 80).Frames[1:])

	// stretches is the number of stretches that are left, and compared is the number of comparisons before that.
	for name, test := range map[string]struct {
		audio     [][]byte
		stretches int
		compared  int
		crowded   bool
	}{
		"few":           {slices.Concat(made[:300], made[5:6], made[200:]), 3, 2, false},
		"other numbers": {slices.Concat(made[:300], samples, made[300:]), 3, 0, false},
		"many":          {slices.Concat(made[:300], slices.Repeat(made[5:6], 130), made[200:]), 121, 120, true},
		"many with one": {across, 130, 120, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := openFile(t.Context(), bytes.NewReader(append(flactest.FixedInfo(80, 0), slices.Concat(test.audio...)...)))
			require.NoError(t, err)

			found, err := explorer{walk: walker}.inspect(t.Context())
			require.NoError(t, err)

			found.cut()

			last := found.stretches[len(found.stretches)-1]

			assert.Len(t, found.stretches, test.stretches)
			assert.Equal(t, test.compared, found.compared)
			assert.Equal(t, test.crowded, found.crowded)
			assert.Equal(t, walker.Position.Limit.Sample, last.next)
		})
	}
}

// TestLenStretches checks which frames make up a stretch, by the length of streams that repeat some of their frames.
func TestLenStretches(t *testing.T) {
	t.Parallel()

	const frames, size = 600, 80

	made := flactest.FixedRecording(176, 2, frames, size).Frames
	repeat, zeros := made[10:20], make([]byte, len(made[0]))

	// holes is the stream with 20 damaged frames.
	holes := slices.Clone(made)
	for at := 100; at < 500; at += 20 {
		holes[at] = zeros
	}

	small := [][]byte{flactest.Silence(2, size).ConstantFrame(100)}

	// These frames have one channel.
	mono := flactest.FixedRecording(189, 1, 410, size).Frames[400:]

	// A copy of the start of the stream comes before another stream, which lacks its first frames.
	late := flactest.FixedRecording(196, 2, 800, size).Frames[700:]
	marked := slices.Concat([][]byte{flactest.FixedInfo(size, 0)}, made[400:], [][]byte{flactest.FixedInfo(size, 1)}, late)

	// want is the length in frames.
	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"damaged frames":                 {slices.Concat(holes, repeat), frames},
		"a lost frame after a small one": {slices.Concat(made[:100], small, made[102:300], made[50:100], small), 300},
		"another marker after a copy":    {slices.Concat(made[:300], made[100:400], marked), frames},
		"another format":                 {slices.Concat(made[:300], made[200:400], mono, made[410:]), 400},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			checkLength(t, append(flactest.FixedInfo(size, 0), slices.Concat(test.audio...)...), test.want*size)
		})
	}
}

// TestLenCrowded checks how many stretches are told apart, by the length of streams that end with a repeat. There can be
// 256 of them, and 120 comparisons. The last of them then goes up to the end of the file.
func TestLenCrowded(t *testing.T) {
	t.Parallel()

	const frames, size = 900, 80

	made := flactest.FixedRecording(176, 2, frames, size).Frames
	repeat := made[10:20]

	// again returns the start of the stream with a frame of it again so many times. Each needs a comparison.
	again := func(times int) [][]byte { return slices.Concat(made[:300], slices.Repeat(made[5:6], times)) }

	// want is the length in frames.
	for name, test := range map[string]struct {
		audio [][]byte
		want  int64
	}{
		"the last comparison finds the highest": {slices.Concat(again(119), made[250:], repeat), frames},
		"it comes after the last comparison":    {slices.Concat(again(120), made[250:], repeat), 300},
		"the last goes up to the end":           {slices.Concat(again(140), made[250:]), frames},
		"the last stretch is the highest":       {slices.Concat(thin(made, 255), made[800:], repeat), frames},
		"the highest comes after the last":      {slices.Concat(thin(made, 256), made[800:], repeat), 766},
		"after it, up to the end":               {slices.Concat(thin(made, 256), made[800:]), frames},
		"another stream after the last":         {slices.Concat(thin(made, 280), made[850:], flactest.FixedRecording(179, 2, 1200, size).Frames), frames},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// A length that no frame ends at changes nothing.
			for _, total := range []uint64{0, 1500 * size} {
				checkLength(t, append(flactest.FixedInfo(size, total), slices.Concat(test.audio...)...), test.want*size, "with a length of %d", total)
			}
		})
	}
}

// TestSeekCrowded checks seeks in a stream that lacks so many parts that not all stretches are told apart. Each seek
// still finds its frame, or the silence for it, and only the first one reads every header.
func TestSeekCrowded(t *testing.T) {
	t.Parallel()

	const frames, lacking = 1200, 900

	made := flactest.FixedRecording(164, 2, frames, partBlock)
	audio := flactest.FixedInfo(partBlock, 0)

	for at, each := range made.Frames {
		if at >= lacking || at%3 == 0 {
			audio = append(audio, each...)
		} else {
			clear(made.Samples[2*at*partBlock : 2*(at+1)*partBlock])
		}
	}

	walker, err := openFile(t.Context(), bytes.NewReader(audio))
	require.NoError(t, err)
	requireAt(t, walker, made, 500*partBlock, "first seek")

	parts := &walker.Parts[0]

	for at := range frames {
		requireAt(t, walker, made, int64(at*partBlock+3), "later seek")
		require.Same(t, parts, &walker.Parts[0])
	}
}

// TestLenLongGap checks that Measure reads a long gap only a few times, however many stretches have frames that are
// missing there. It could otherwise read the file hundreds of times. In an Ogg file, the gap lies between two pages. It
// can also hold those of another stream.
func TestLenLongGap(t *testing.T) {
	t.Parallel()

	const size, repeats = 80, 110

	made := flactest.FixedRecording(216, 2, 300, size).Frames
	gap := make([]byte, 4<<20)

	// The pages of another Ogg stream are no bytes of the first one, but Measure reads them too.
	others := flactest.OggStream{Segments: 255, Serial: flactest.OtherSerial}.Pages(flactest.FixedInfo(size, 0), slices.Repeat([][]byte{gap[:60000]}, 70)...)
	starts := make([][]byte, 0, repeats*(20+repeats))

	for at := range repeats {
		starts = append(starts, made[:20+at]...)
	}

	// Each case has the frames before the gap and after it.
	for name, audio := range map[string]struct{ before, after [][]byte }{
		"repeats": {made[:5], slices.Concat(made[7:20], slices.Repeat(made[5:6], repeats))},
		"starts":  {made[:8], slices.Concat(made[200:210], starts)},
		// The first frames after the number 0 are those that the first stretch has after the gap.
		"starts, far": {made[8:16], slices.Concat(made[200:210], slices.Repeat(slices.Concat(made[:1], made[16:24]), repeats))},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, total := range []uint64{0, 800} {
				info := flactest.FixedInfo(size, total*size)

				// Each frame has a page of its own.
				pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(info, slices.Concat(audio.before, audio.after)...)

				for kind, file := range map[string][]byte{
					"native": slices.Concat(info, slices.Concat(audio.before...), gap, slices.Concat(audio.after...)),
					"ogg":    slices.Concat(slices.Insert(slices.Clone(pages), 1+len(audio.before), gap)...),
					"pages":  slices.Concat(slices.Insert(pages, 1+len(audio.before), others[1:]...)...),
				} {
					assert.Less(t, readsOf(t, file, flactest.ReadSize), 24*len(file)/flactest.ReadSize, "%s, with a length of %d", kind, total)
				}
			}
		})
	}
}

// TestLenLongVideo checks that Measure goes over a long video only a few times, however many stretches have a frame that
// is missing. A false header is in its place, and the audio ends before that frame does. The video lies after the
// audio, or between two parts of it. Measure could otherwise read it more than a hundred times.
func TestLenLongVideo(t *testing.T) {
	t.Parallel()

	const size, repeats = 80, 110

	made := flactest.FixedRecording(216, 2, 300, size).Frames
	hole := slices.Concat(flactest.LongStart(5), slices.Concat(made[5:7]...))
	audio := slices.Concat(made[:5], [][]byte{hole}, made[7:20], slices.Repeat(made[5:6], repeats))
	video := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, strings.Repeat("o", 65_025)), 70)

	for _, total := range []uint64{0, 900} {
		pages := flactest.OggStream{Segments: 2, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(size, total*size), audio...)
		// The last page is missing, so nothing shows that the stream has ended before the video.
		pages = pages[:len(pages)-1]

		for _, at := range []int{60, len(pages)} {
			file := slices.Concat(
				flactest.OggDecoy(flactest.OggFirst), slices.Concat(pages[:at]...), video, slices.Concat(pages[at:]...),
			)

			assert.Less(t, readsOf(t, file, flactest.ReadSize), 24*len(file)/flactest.ReadSize, "page %d, with a length of %d", at, total)
		}
	}
}

// TestLenLongFrame checks that Measure reads a frame of 1 MB that fails only a few times, although all later frames lie
// inside it. More than a hundred of them repeat one that is missing, so Measure comes to the long frame for each.
func TestLenLongFrame(t *testing.T) {
	t.Parallel()

	const size, repeats, channel = 80, 110, 65535 * 2

	made := flactest.FixedRecording(216, 2, 300, size).Frames
	inside := slices.Concat(
		make([]byte, len(made[5])+len(made[6])), slices.Concat(made[7:20]...), bytes.Repeat(made[5], repeats),
	)

	// Each channel starts with a byte for its type. The first one holds the later frames.
	first := slices.Concat([]byte{flactest.Verbatim << 1}, inside, make([]byte, channel-len(inside)))
	others := bytes.Repeat(slices.Concat([]byte{flactest.Verbatim << 1}, make([]byte, channel)), 7)

	for _, total := range []uint64{0, 900} {
		// The two bytes at the end are a wrong CRC.
		file := slices.Concat(
			flactest.FixedInfo(size, total*size), slices.Concat(made[:5]...), flactest.LongHeader(5).Bytes(), first, others, []byte("no"),
		)

		assert.Less(t, readsOf(t, file, flactest.ReadSize), 50*len(file)/flactest.ReadSize, "with a length of %d", total)
	}
}

// TestVideoAfterEnd checks the length when the search for a frame after the last one goes far past the end of the stream.
// The pages of the video that it goes over do not count, nor does one inside the last frame.
func TestVideoAfterEnd(t *testing.T) {
	t.Parallel()

	// The last frame holds the start of a verbatim one of 65,535 samples, so the walker reads on for the rest of that.
	header := []byte{0xff, 0xf8, 0x79, 0x18, 0x00, 0xff, 0xfe}
	start := slices.Concat(header, []byte{flactest.CRC8(header), 0x02, 0})

	rest := slices.Repeat([][]byte{make([]byte, 2000)}, 200)

	// want is the length in frames.
	for name, test := range map[string]struct {
		// size is the block size. A frame of 800 samples takes up two pages.
		size int
		// before is the number of frames of another stream that is cut off before this one.
		before int
		want   int
	}{
		"four times as many bytes":  {500, 11, 100},
		"fewer than four times":     {800, 30, 30},
		"a little fewer than those": {800, 26, 26},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made, other := flactest.FixedRecording(307, 2, 99, test.size).Frames, flactest.FixedRecording(308, 2, test.before, test.size).Frames
			last := flactest.Noise(309, 2, test.size, 16)

			for at := range len(start) / 2 {
				last.Channels[1][400+at] = int64(int16(binary.BigEndian.Uint16(start[2*at:])))
			}

			frames, total := slices.Concat(made[1:], [][]byte{last.Frame(99)}, rest), uint64(100*test.size/partBlock)

			for _, video := range []int{0, 3000, 60_000} {
				checkLength(t, flactest.OggVideo(flactest.FixedInfo(partBlock, total*partBlock), func(int, int) int { return video }, other, frames), int64(test.want*test.size), "with %d bytes of video", video)
			}
		})
	}
}
