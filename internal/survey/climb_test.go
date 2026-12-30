// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/internal/walk"
)

// TestLenFormatChange checks that the length ends where the format changes, whatever follows, and that Read stops there.
func TestLenFormatChange(t *testing.T) {
	t.Parallel()

	const size = 80

	first := flactest.FixedRecording(25, 2, 600, size)

	// Each case has the frames after the first stream.
	for name, others := range map[string][]byte{
		"to one with more frames":        flactest.FixedRecording(26, 1, 900, size).From(0),
		"to one with fewer frames":       flactest.FixedRecording(27, 3, 300, size).From(0),
		"twice":                          append(flactest.FixedRecording(28, 1, 700, size).From(0), flactest.FixedRecording(29, 3, 300, size).From(0)...),
		"and comes back":                 append(flactest.FixedRecording(30, 1, 900, size).From(0), flactest.FixedRecording(31, 2, 500, size).From(0)...),
		"and comes back with more of it": append(flactest.FixedRecording(32, 1, 50, size).From(0), flactest.FixedRecording(33, 2, 900, size).From(0)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			walker, err := openFile(t.Context(), bytes.NewReader(append(first.From(0), others...)))
			require.NoError(t, err)

			length := walker.Position.Limit.Sample
			require.Equal(t, int64(600*size), length)

			for _, sample := range []int64{0, length - 1} {
				require.NoError(t, Find(t.Context(), walker, sample))

				got, err := flactest.ReadAll(walker.Read, 1000)
				require.Equal(t, walk.ErrFormatChanged, err)
				assert.Equal(t, first.Samples[2*sample:], got)
			}
		})
	}
}

// TestLenManyDamaged checks that Measure does not take a repeat for the end of the stream when it has passed over that
// repeat, which it does after thousands of damaged frames.
func TestLenManyDamaged(t *testing.T) {
	t.Parallel()

	const size, frames = 4096, 200

	made := flactest.FixedRecording(305, 2, frames, size).Frames
	lost := make([][]byte, 0, 3000)

	for number := range uint64(cap(lost)) {
		lost = append(lost, flactest.Damaged(flactest.Silence(2, size).ConstantFrame(number%frames)))
	}

	audio := slices.Concat(made, lost, made[150:151])
	info := flactest.FixedInfo(size, 0)

	// Each case has the same frames in another container.
	for name, file := range map[string][]byte{
		"native": slices.Concat(info, slices.Concat(audio...)),
		"ogg":    slices.Concat(flactest.OggStream{Segments: 40, Serial: flactest.FLACSerial}.Pages(info, audio...)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			checkLength(t, file, frames*size)
		})
	}
}

// TestLenFrameInside checks that Measure does not search the bytes of the last frame of a stream. Its audio holds a whole
// frame with a higher number, and another stream follows.
func TestLenFrameInside(t *testing.T) {
	t.Parallel()

	const size, frames = 256, 200

	made, other := flactest.FixedRecording(306, 2, frames, size).Frames, flactest.FixedRecording(307, 2, 8, size).From(0)
	hidden, holder := flactest.Noise(308, 2, 16, 16).Frame(frames+5), flactest.Silence(2, size)

	// A sample takes two bytes.
	for at := range (len(hidden) + 1) / 2 {
		holder.Channels[0][at] = int64(int16(binary.BigEndian.Uint16(append(hidden, 0)[2*at:])))
	}

	made[frames-1] = holder.Frame(frames - 1)
	require.True(t, bytes.Contains(made[frames-1], hidden))

	info := flactest.FixedInfo(size, 0)

	checkLength(t, slices.Concat(info, slices.Concat(made...), info, other), frames*size)
}

// delayed returns an Ogg file without a length in STREAMINFO, in which a long run of a video lies between two pages of
// the audio.
//
// Parameters:
//   - size: the number of samples in a frame.
//   - before: the number of pages of the audio before the video, or how many come after it when it is negative.
//   - video: the number of pages of the video, which have 60,000 bytes each.
//   - streams: the frames of the streams, which follow each other and have the same number.
//
// Returns:
//   - []byte: the file.
func delayed(size, before, video int, streams ...[][]byte) []byte {
	var pages [][]byte

	for _, frames := range streams {
		layout := flactest.OggStream{Segments: 8, Serial: flactest.FLACSerial}
		pages = slices.Concat(pages, layout.Pages(flactest.FixedInfo(uint16(size), 0), frames...))
	}

	if before < 0 {
		before += len(pages)
	}

	run := bytes.Repeat(flactest.OggPacket(flactest.OtherSerial, 0, string(make([]byte, 60_000))), video)

	return slices.Concat(flactest.OggDecoy(flactest.OggFirst), slices.Concat(slices.Insert(pages, before, run)...))
}

// TestLenDelayed checks that the first look of Measure does not jump over the end of the stream where a video takes up
// most of the bytes. The stream ends with a repeat, or a part of another one follows it.
func TestLenDelayed(t *testing.T) {
	t.Parallel()

	// Each case places the video in the file and tells which frames follow the stream.
	for name, test := range map[string]struct {
		// size is the number of samples in a frame, and frames the number of frames in the stream.
		size, frames int
		// from and to are the frames that follow. They are the stream's own when own is set, and those of another one
		// otherwise.
		from, to int
		own      bool
		// before and video tell where the video is and how long it is.
		before, video int
	}{
		"little audio before the video":   {80, 16, 0, 400, false, 2, 1},
		"little audio after the video":    {80, 106, 102, 105, true, -1, 5},
		"more samples than before":        {1000, 20, 0, 400, false, 2, 20},
		"more samples than after":         {1000, 200, 190, 199, true, -2, 5},
		"fewer for each byte than before": {1000, 60, 50, 59, true, -4, 2},
		"fewer for each byte than after":  {1000, 60, 0, 200, false, 2, 20},
		"numbers that go up":              {80, 115, 205, 210, false, -1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made := flactest.FixedRecording(301, 2, test.frames, test.size).Frames
			streams := [][][]byte{slices.Concat(made, made[min(test.from, test.frames):min(test.to, test.frames)])}

			if !test.own {
				streams = [][][]byte{made, flactest.FixedRecording(302, 2, test.to, test.size).Frames[test.from:]}
			}

			checkLength(t, delayed(test.size, test.before, test.video, streams...), int64(test.frames*test.size))
		})
	}
}

// TestLenDelayedErrors checks that Measure gives every read error while it goes back over such a jump.
func TestLenDelayedErrors(t *testing.T) {
	t.Parallel()

	made := flactest.FixedRecording(301, 2, 106, 1000).Frames

	requireReadErrors(t, delayed(1000, -2, 20, slices.Concat(made, made[102:105])), flactest.ReadSize)
}

// TestLenDelayedReads checks that Measure does not search every jump of its first look in a healthy Ogg file.
func TestLenDelayedReads(t *testing.T) {
	t.Parallel()

	const size, frames = 1000, 1200

	loud, other := flactest.FixedRecording(303, 2, frames, size).Frames, flactest.FixedRecording(304, 2, frames/2, size).Frames
	grown := slices.Clone(loud)

	for number := range uint64(frames / 2) {
		grown[number] = flactest.Silence(2, size).ConstantFrame(number)
	}

	video := func(length func(page int) int, streams ...[][]byte) []byte {
		return flactest.OggVideo(flactest.FixedInfo(partBlock, 0), func(_, page int) int { return length(page) }, streams...)
	}
	shorter := func(page int) int {
		if page > 200 {
			return 0
		}

		return 30_000
	}

	// Measure takes fewer reads than most says. Each file is large, so only its own subtest makes it.
	for name, test := range map[string]struct {
		file func() []byte
		most int
	}{
		"growing frames":   {func() []byte { return video(func(int) int { return 0 }, grown) }, 200},
		"a shorter stream": {func() []byte { return video(func(int) int { return 10_000 }, loud, other) }, 500},
		"a shorter video":  {func() []byte { return video(shorter, loud) }, 350},
		"a long video":     {func() []byte { return delayed(size, -3, 100, loud) }, 700},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Less(t, readsOf(t, test.file(), flactest.ReadSize), test.most)
		})
	}
}

// TestFurther checks how far the first look jumps from a frame in the middle of the file. It checks every frame where
// at most 32 KiB of the audio lie on one side of it, which only an Ogg file can hide. It halves the bytes when the
// search ends before the last frame.
func TestFurther(t *testing.T) {
	t.Parallel()

	const (
		// all is the number of frames.
		all             = 1000
		low, last       = 5_000_000, 10_000_000
		next, jump, end = low + 300, low + low/4, last + 1
		// pages is the number of bytes at the end of a search in an Ogg file in which it checks every frame.
		pages = 256 << 10
	)

	// The only frame has 1 KiB, so 32 of that size take 32 KiB.
	whole := flactest.Noise(1, 1, 1013, 8).Frame(0)
	require.Len(t, whole, 1<<10)

	page := flactest.OggStream{Segments: 5, Serial: flactest.FLACSerial}.Pages(flactest.FixedInfo(1013, 0), whole)

	// want is the place where the first look goes on.
	for name, test := range map[string]struct {
		// paged reports whether the file is an Ogg one.
		paged bool
		// frame is the number of the frame, and total the length in STREAMINFO in frames.
		frame, total int64
		// high is where the search ends.
		high, want int64
	}{
		"near the start":              {true, 32, 0, end, next},
		"after the start":             {true, 33, 0, end, jump},
		"before the end":              {true, all - 33, 0, end, jump},
		"near the end":                {true, all - 32, 0, end, next},
		"near an end that is certain": {true, all - 32, all, end, jump},
		"past the last number":        {true, all + 1, 0, end, jump},
		"a native file":               {false, 32, 0, end, jump},
		"a search that ends before":   {false, 32, 0, next + walkSize + 2, next + walkSize/2 + 1},
		"near the end of the search":  {false, 32, 0, next + walkSize, next},
		"an Ogg search that ends":     {true, 100, 0, next + pages + 2, next + pages/2 + 1},
		"near the end of that search": {true, 100, 0, next + pages, next},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := whole
			if test.paged {
				file = slices.Concat(page...)
			}

			walker, err := openStream(t.Context(), bytes.NewReader(file))
			require.NoError(t, err)

			walker.Position.Total, walker.Position.Limit.Sample = test.total*partBlock, all*partBlock

			at := timeline.Frame{Offset: low, Sample: test.frame * partBlock, Header: numbered(test.frame, partBlock, false)}

			assert.Equal(t, test.want, explorer{walk: walker}.further(at, next, span{last: last, high: test.high}))
		})
	}
}

// TestLenHeaders checks that the file does not move back for each frame when no two numbers in a row show what they
// count.
func TestLenHeaders(t *testing.T) {
	t.Parallel()

	const frames = 2000

	made := &flactest.Recording{Frames: nil, Samples: nil}
	for at := range uint64(frames) {
		part := flactest.Noise(at, 1, 16, 8)
		made.Add(part, part.Header(17*at))
	}

	_, err := openFile(t.Context(), &flactest.BrittleFile{Reader: bytes.NewReader(made.From(0)), Reads: frames, Seeks: 20})
	require.NoError(t, err)
}

// TestLenFalseHeaders checks that the first look of Measure for the end of the stream does only a limited amount of work,
// also when the file gives a size far above its own. The look goes from frame to frame near both ends of the file and
// where the numbers go down. A false header comes before each frame there, for a frame of about 1 MB.
func TestLenFalseHeaders(t *testing.T) {
	t.Parallel()

	const size, frames = 16, 1400

	made := flactest.FixedRecording(5, 1, 2*frames, size).Frames
	hidden := make([][]byte, 0, len(made))

	for number, each := range made {
		hidden = append(hidden, append(flactest.LongStart(uint64(number)), each...))
	}

	// The last false frame needs these bytes. Each of them can be the type of a channel too.
	rest := bytes.Repeat([]byte{flactest.Verbatim << 1}, 1_200_000)

	// Each case has the frames of a file, some with a false header before them.
	for name, audio := range map[string][][]byte{
		"at the ends":        hidden,
		"where they go down": slices.Concat(made[:frames], hidden[frames:], made),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file := slices.Concat(flactest.FixedInfo(size, 0), slices.Concat(audio...), rest)

			// The look and the searches after it can each reach the limit once. The rest is for the work that has none.
			most := 4 * int64(4*len(file)+16<<20)

			for _, claimed := range []int64{int64(len(file)), 1 << 40} {
				walker, err := openFile(t.Context(), io.NewSectionReader(bytes.NewReader(file), 0, claimed))
				require.NoError(t, err)

				assert.Less(t, walker.Source.Work.Done, most, "with a size of %d", claimed)
			}
		})
	}
}

// TestLenLooseBytes checks that Measure does not read the file again for each frame that it checks when other bytes lie
// between the frames.
func TestLenLooseBytes(t *testing.T) {
	t.Parallel()

	const size, frames = 80, 6000

	quiet := flactest.Silence(1, size)
	loose := make([][]byte, 0, frames)

	for number := range uint64(frames) {
		// The frames are as short as they can be, so many of them lie near the ends of the file.
		header := quiet.Header(number)

		header.BlockSize, header.Stored = flactest.BlockSize8, []byte{size - 1}

		loose = append(loose, append(header.Frame(make([]byte, 3)), 'o'))
	}

	info := flactest.VariableInfo(44100, 1, 16)

	// Each case has the same frames in another container.
	for name, file := range map[string][]byte{
		"native": slices.Concat(info, slices.Concat(loose...)),
		"ogg":    slices.Concat(flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(info, loose...)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Less(t, readsOf(t, file, flactest.ReadSize), 100)
		})
	}
}
