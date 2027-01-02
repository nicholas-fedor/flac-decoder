// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"io"
	"runtime"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// TestSourceHold checks which bytes stay unused while the metadata is read. Those are the ones from the first place on
// where a search for the audio stops, up to the size of the largest frame.
func TestSourceHold(t *testing.T) {
	t.Parallel()

	header, start := flactest.Noise(1, 2, 100, 16).Header(0).Bytes(), flactest.VariableInfo(44100, 2, 16)
	page := flactest.OggPacket(flactest.FLACSerial, flactest.OggFirst, "other")

	// from is the first byte that stays unused, and held is what starts there.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, reader := range []io.Reader{bytes.NewReader(tt.data), iotest.OneByteReader(bytes.NewReader(tt.data))} {
				input := New(t.Context(), reader)

				got, err := io.ReadAll(input)
				require.NoError(t, err)
				assert.Equal(t, tt.data, got)
				assert.Equal(t, tt.data[tt.from:], input.buffer.Bytes())
				assert.Equal(t, int64(tt.from), input.offset)
				assert.Equal(t, input.buffer.Len(), input.ahead)
				assert.Equal(t, tt.held, input.held)

				input.Pass(1)
				assert.Equal(t, landmarkNone, input.held, "once it is used up")
			}
		})
	}
}

// TestSourceIndexed checks that the metadata keeps a seek table only where its offsets lead to the frames. A stream that
// cannot seek and an Ogg file give the first point, and what comes after the table.
func TestSourceIndexed(t *testing.T) {
	t.Parallel()

	first := flactest.SeekPoint{Sample: 800, Offset: 0, BlockSize: 80}
	table := flactest.SeekTable(first, flactest.SeekPoint{Sample: 1600, Offset: 900, BlockSize: 80})
	native := flactest.FixedInfo(80, 0, table, flactest.Block{Type: flactest.TypePadding, Body: make([]byte, 100), Last: true})
	paged := slices.Concat(flactest.OggStream{Segments: 20, Serial: flactest.FLACSerial}.Pages(native)...)

	// want is the number of points that the metadata gives.
	for name, tt := range map[string]struct {
		data []byte
		file bool
		want int
	}{
		"a native file":   {native, true, 2},
		"a native stream": {native, false, 1},
		"an Ogg file":     {paged, true, 1},
		"an Ogg stream":   {paged, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := New(t.Context(), bytes.NewReader(tt.data))

			if tt.file {
				var err error

				input, err = NewFile(t.Context(), bytes.NewReader(tt.data))
				require.NoError(t, err)
			}

			blocks, err := metadata.Read(input, metadata.TypeSeekTable)
			require.NoError(t, err)
			require.Len(t, blocks.SeekTable, tt.want)
			assert.Equal(t, metadata.SeekPoint{Sample: 800, Offset: 0, BlockSize: 80}, blocks.SeekTable[0])
			assert.Equal(t, tt.want == 2, input.Indexed())
		})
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

	// start is what the metadata holds before the zeros.
	for name, start := range map[string][]byte{
		"a header": whole[:20],
		"frames":   bytes.Repeat(whole, 3),
		"a marker": flactest.VariableInfo(44100, 2, 16),
		"a page":   flactest.OggPacket(flactest.FLACSerial, flactest.OggFirst, "other"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := New(t.Context(), io.MultiReader(bytes.NewReader(start), zeros))

			_, err := io.CopyN(io.Discard, input, 3*maxFrameSize)
			require.NoError(t, err)
			assert.Less(t, input.buffer.Len(), maxFrameSize)
		})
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

	// Each case has a file with long metadata after a tag.
	for name, data := range map[string][]byte{
		"native":    slices.Concat(tag, head),
		"ogg":       append(tag, slices.Concat(pages...)...),
		"wrong tag": append(wrong, slices.Concat(pages...)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := New(t.Context(), iotest.OneByteReader(bytes.NewReader(data)))

			_, err := metadata.Read(input, metadata.TypeStreamInfo)
			require.NoError(t, err)
			assert.Equal(t, NoLimit, input.markers)
			assert.LessOrEqual(t, input.buffer.Len(), readSize)
		})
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

	// data holds the last bytes of the metadata so far. want reports whether the metadata of a stream in them reaches
	// the end.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := newSource(bytes.NewReader(nil))
			input.buffer.Write(tt.data)

			assert.False(t, input.holdsStart(latest), "when the marker is found")

			input.markers = 0
			assert.Equal(t, tt.want, input.holdsStart(latest))
		})
	}
}

// TestSourceHoldsStartMemory checks that a large block costs little memory, since a full buffer can hold one of nearly
// 16 MiB. The test does not run in parallel, since the memory counts for the whole process.
func TestSourceHoldsStartMemory(t *testing.T) {
	const size = 18 << 16

	block := flactest.Block{Type: flactest.TypeSeekTable, Body: make([]byte, size), Last: true}
	input := newSource(bytes.NewReader(nil))

	input.buffer.Write(flactest.FixedInfo(64, 0, block))

	input.markers = 0

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	assert.True(t, input.holdsStart(1))
	runtime.ReadMemStats(&after)

	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(size/8))
}
