// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// errBroken is what the readers of these tests fail with.
var errBroken = errors.New("broken")

// steps is a reader that gives each of its steps in turn, and io.EOF after the last one.
type steps []step

// step is what one read gives.
type step struct {
	// err is the error.
	err error
	// data holds the bytes, at most as many as the read has room for.
	data []byte
}

// readerFunc is a function that reads.
type readerFunc func(buffer []byte) (int, error)

// Read gives the next step.
func (s *steps) Read(buffer []byte) (int, error) {
	if len(*s) == 0 {
		return 0, io.EOF
	}

	next := (*s)[0]
	*s = (*s)[1:]

	return copy(buffer, next.data), next.err
}

// Read calls the function.
func (f readerFunc) Read(buffer []byte) (int, error) {
	return f(buffer)
}

// pattern returns bytes that show where they are from.
func pattern(size int) []byte {
	data := make([]byte, size)
	for at := range data {
		data[at] = byte(at * 7 / 5)
	}

	return data
}

// newSource returns a source that has read nothing.
func newSource(reader io.Reader) *source {
	return &source{
		input: input{reader: reader, ctx: context.Background()}, file: nil, err: nil, buffer: bytes.Buffer{}, offset: 0, moved: false, markers: unknown,
	}
}

// TestSourceMore checks that the unused bytes keep their start while the buffer grows and moves.
func TestSourceMore(t *testing.T) {
	t.Parallel()

	data := pattern(10 * readSize)
	input := newSource(bytes.NewReader(data))
	used := 0

	for {
		window, err := input.More()
		if err != nil {
			require.Equal(t, io.EOF, err)

			break
		}

		require.True(t, bytes.HasPrefix(data[used:], window), "after %d bytes", used)

		// Half of the window is used each time, so the rest has to move.
		used += len(input.pass(len(window) / 2))
	}

	assert.Equal(t, data[used:], input.buffer.Bytes())
	assert.Equal(t, int64(used), input.offset)
}

// TestSourceErrors checks that an error is given once and after the bytes that came with it, that the
// next read tries again, and that the end stays the end.
func TestSourceErrors(t *testing.T) {
	t.Parallel()

	input := newSource(&steps{{errBroken, []byte("ab")}, {nil, nil}, {nil, []byte("c")}, {errBroken, nil}, {io.EOF, []byte("d")}})

	require.NoError(t, input.fill(unknown))
	assert.Equal(t, "ab", input.buffer.String())

	err := input.fill(unknown)
	require.ErrorIs(t, err, errBroken)
	require.ErrorIs(t, err, errRead)

	require.NoError(t, input.fill(unknown))
	assert.Equal(t, "abc", input.buffer.String())
	require.ErrorIs(t, input.fill(unknown), errBroken)

	require.NoError(t, input.fill(unknown))
	require.Equal(t, io.EOF, input.fill(unknown))
	require.Equal(t, io.EOF, input.fill(unknown))
	assert.Equal(t, "abcd", input.buffer.String())
}

// TestSourceNoProgress checks that a reader that gives nothing is given up on.
func TestSourceNoProgress(t *testing.T) {
	t.Parallel()

	input := newSource(readerFunc(func([]byte) (int, error) { return 0, nil }))

	require.ErrorIs(t, input.fill(unknown), io.ErrNoProgress)
}

// TestSourceLimit checks that a window stops growing at the size of the largest frame.
func TestSourceLimit(t *testing.T) {
	t.Parallel()

	input := newSource(readerFunc(func(buffer []byte) (int, error) { return len(buffer), nil }))

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.GreaterOrEqual(t, input.buffer.Len(), maxFrameSize)
	assert.Less(t, input.buffer.Len(), 2*maxFrameSize)
}

// TestSourceAllow checks how much work searches can do. It is four times the size of the part that they go over, and 16
// MiB more. Work before that does not count.
func TestSourceAllow(t *testing.T) {
	t.Parallel()

	const before, size = 1000, 100 << 20

	var input source

	input.work = before
	input.allow(size)

	input.work += 4*size + 16<<20 - 1
	assert.False(t, input.spent())

	input.work++
	assert.True(t, input.spent())
}

// TestLenLongGap checks that Open reads a long gap only a few times, however many stretches have frames that are missing
// there. It could otherwise read the file hundreds of times. In an Ogg file, the gap lies between two pages. It can also
// hold those of another stream.
func TestLenLongGap(t *testing.T) {
	t.Parallel()

	const size, repeats = 80, 110

	made := fixedStream(216, 2, 300, size).frames
	gap := make([]byte, 4<<20)

	// The pages of another Ogg stream are no bytes of the first one, but Open reads them too.
	others := flactest.OggStream{Segments: 255, Serial: flacSerial + 1}.Pages(fixedInfo(size, 0), slices.Repeat([][]byte{gap[:60000]}, 70)...)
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

// TestLenManySamples checks that Open decodes only a limited number of samples to compare frames. A frame of a few bytes
// can hold half a million. It could otherwise go through this file hundreds of times, which takes seconds.
func TestLenManySamples(t *testing.T) {
	t.Parallel()

	const frames, starts = 40, 100

	audio := make([][]byte, 0, frames*(1+starts))

	for number := range uint64(frames) {
		header := flactest.Header{
			Stored: []byte{0xff, 0xfe}, Number: number, BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRate44100,
			Channels: 7, BitDepth: flactest.BitDepth16, Variable: false,
		}

		// Each channel is silent.
		audio = append(audio, header.Frame(make([]byte, 8*3)))
	}

	again := slices.Clone(audio)
	for at := maxCompared; at < frames; at++ {
		again[at] = damaged(again[at])
	}

	file := slices.Concat(streamInfo(44100, 8, 16), slices.Concat(audio...), bytes.Repeat(slices.Concat(again...), starts))

	assert.Less(t, readsOf(t, file, readSize), 100)
}

// TestSourceRelease checks that a buffer grown by a frame that looks endless is given up once its bytes are
// used, and that those left over stay.
func TestSourceRelease(t *testing.T) {
	t.Parallel()

	data := pattern(256)
	input := newSource(readerFunc(func(buffer []byte) (int, error) { return copy(buffer, data), nil }))

	input.buffer.Grow(maxKept + 1)

	require.NoError(t, input.fill(unknown))
	assert.Equal(t, data, input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)

	input.buffer.Grow(maxKept + 1)
	input.pass(100)

	require.NoError(t, input.fill(unknown))
	assert.Equal(t, slices.Concat(data[100:], data), input.buffer.Bytes())
	assert.Less(t, input.buffer.Cap(), 3*readSize)
}

// TestSourceFile checks that a source reads a file from wherever it is moved to.
func TestSourceFile(t *testing.T) {
	t.Parallel()

	data := pattern(3 * readSize)
	file := bytes.NewReader(data)
	input := newSource(file)
	input.file, input.moved = file, true

	// expect reads bytes and compares them with those of the file.
	expect := func(offset, size int) {
		t.Helper()

		got := make([]byte, size)

		_, err := io.ReadFull(input, got)
		require.NoError(t, err)
		assert.Equal(t, data[offset:offset+size], got)
		assert.Equal(t, int64(offset+size), input.offset+int64(input.ahead))
	}

	expect(0, 10)

	// Within the bytes at hand, and past them.
	for _, ahead := range []int{100, 2 * readSize} {
		at := int(input.offset) + input.ahead + ahead

		offset, err := input.Seek(int64(ahead), io.SeekCurrent)
		require.NoError(t, err)
		assert.Equal(t, int64(at), offset)
		expect(at, 20)
	}

	input.held = landmarkHeader
	input.moveTo(place{offset: 5})
	assert.Equal(t, landmarkNone, input.held)
	expect(5, 10)
	expect(15, 50)

	input.moveTo(place{offset: int64(len(data)) + 7})

	_, err := input.Read(make([]byte, 1))
	require.Equal(t, io.EOF, err)

	// The end of the file is not the end of the source.
	input.moveTo(place{offset: int64(len(data)) - 1})
	expect(len(data)-1, 1)

	_, err = input.Seek(0, io.SeekStart)
	require.ErrorIs(t, err, errors.ErrUnsupported)

	_, err = newSource(file).Seek(1, io.SeekCurrent)
	require.ErrorIs(t, err, errors.ErrUnsupported)
}

// TestSourceOgg checks the places of the bytes that a source gives from an Ogg file, when it holds one page and when
// it holds all of them. A source does not move by a number of bytes there.
func TestSourceOgg(t *testing.T) {
	t.Parallel()

	head := fixedInfo(16, 0, flactest.Block{Type: flactest.TypePadding, Last: true, Body: pattern(700)})
	pages := flactest.OggStream{Segments: 1, Serial: flacSerial}.Pages(head)
	places := flactest.OggPlaces(pages)
	file := slices.Concat(pages...)

	for _, ahead := range []bool{false, true} {
		// The end of the file comes with its last bytes.
		input := newSource(iotest.DataErrReader(bytes.NewReader(file)))
		input.file = bytes.NewReader(file)

		start := make([]byte, 4)

		_, err := io.ReadFull(input, start)
		require.NoError(t, err)
		input.Unwrap(start)
		require.NoError(t, input.err)

		_, err = input.Seek(1, io.SeekCurrent)
		require.ErrorIs(t, err, errors.ErrUnsupported)

		for err = nil; ahead && err == nil; {
			_, err = input.More()
		}

		for at := range head {
			if input.buffer.Len() == 0 {
				require.NoError(t, input.fill(unknown))
			}

			assert.Equal(t, int64(places[at]), input.offset, "byte %d", at)
			assert.Equal(t, head[at:at+1], input.pass(1))
			assert.Equal(t, int64(places[at]+1), input.end, "byte %d", at)
		}

		require.Equal(t, io.EOF, input.fill(unknown))
	}
}

// TestSourceRuns checks that a frame cannot go on over an endless number of pages. The size of the reads of a native
// stream does not count.
func TestSourceRuns(t *testing.T) {
	t.Parallel()

	native := newSource(iotest.OneByteReader(bytes.NewReader(make([]byte, maxRuns+100))))

	for range maxRuns + 100 {
		_, err := native.More()
		require.NoError(t, err)
	}

	pages := bytes.Repeat(flactest.OggPacket(flacSerial, 0, "f"), maxRuns+100)
	input := newSource(io.MultiReader(bytes.NewReader(flactest.OggPacket(flacSerial, 0, "\xff\xf8")), bytes.NewReader(pages)))
	input.Unwrap(nil)

	var err error
	for err == nil {
		_, err = input.More()
	}

	require.Equal(t, errTooLarge, err)
	assert.Equal(t, maxRuns+1, input.buffer.Len())
}
