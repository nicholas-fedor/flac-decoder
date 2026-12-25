// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// audio is a run of samples and the format it is stored in.
type audio struct {
	// channels holds the samples of each channel.
	channels [][]int64
	// layout is the channels bits of a frame header.
	layout byte
	// bitDepth is the number of bits in a sample.
	bitDepth int
}

// madeStream is the audio part of a stream.
type madeStream struct {
	// frames holds the bytes of each frame.
	frames [][]byte
	// samples holds the samples of all frames as Read gives them.
	samples []int32
}

// brittleFile is a file that can start to fail.
type brittleFile struct {
	*bytes.Reader

	// reads is the number of reads until every one fails.
	reads int
	// seeks is the number of seeks until every one fails.
	seeks int
}

// hiccupFile is a file that gives a few bytes at a time and fails to read once.
type hiccupFile struct {
	*bytes.Reader

	// left is the number of reads up to the one that fails.
	left int
	// size is the most bytes that a read gives.
	size int
}

// endingContext is a context that is canceled after some checks.
type endingContext struct {
	context.Context //nolint:containedctx // It stands in for the context.

	// checks is the number of checks until it is canceled.
	checks int
}

// outcome is what a stream decodes to.
type outcome struct {
	// end is the error that ended the decode.
	end error
	// samples holds the samples.
	samples []int32
	// info is the format.
	info Info
	// stats counts the frames and the damage.
	stats Stats
	// length is the length that the decoder gives, or 0.
	length int64
}

// depthCodes maps each bit depth that a frame header can give to its bits.
var depthCodes = map[int]byte{8: 1, 12: 2, 16: 4, 20: 5, 24: 6, 32: 7}

// Read reads, or fails.
func (f *brittleFile) Read(buffer []byte) (int, error) {
	f.reads--
	if f.reads < 0 {
		return 0, errBroken
	}

	return f.Reader.Read(buffer)
}

// Seek moves, or fails.
func (f *brittleFile) Seek(offset int64, whence int) (int64, error) {
	f.seeks--
	if f.seeks < 0 {
		return 0, errBroken
	}

	return f.Reader.Seek(offset, whence)
}

// Read reads a few bytes, or fails.
func (f *hiccupFile) Read(buffer []byte) (int, error) {
	f.left--
	if f.left == 0 {
		return 0, errBroken
	}

	return f.Reader.Read(buffer[:min(len(buffer), f.size)])
}

// Err counts the checks.
func (c *endingContext) Err() error {
	c.checks--
	if c.checks < 0 {
		return context.Canceled
	}

	return nil
}

// noise returns random audio that reaches every bit of the bit depth, the same for a seed in every
// run.
func noise(seed uint64, channels, size, bitDepth int) audio {
	random := rand.New(rand.NewPCG(seed, 0))
	made := audio{channels: nil, layout: byte(channels - 1), bitDepth: bitDepth}

	for range channels {
		samples := make([]int64, size)
		for at := range samples {
			samples[at] = random.Int64N(1<<bitDepth) - 1<<(bitDepth-1)
		}

		made.channels = append(made.channels, samples)
	}

	return made
}

// stored returns the audio with its two channels stored in one of the ways to store stereo.
func (a audio) stored(layout byte) audio {
	a.layout = layout

	return a
}

// interleaved returns the samples as Read gives them.
func (a audio) interleaved() []int32 {
	out := make([]int32, 0, len(a.channels)*len(a.channels[0]))

	for at := range a.channels[0] {
		for _, samples := range a.channels {
			out = append(out, int32(samples[at]))
		}
	}

	return out
}

// frame encodes the audio as one frame with verbatim subframes.
func (a audio) frame(number uint64) []byte {
	return a.header(number).Frame(a.subframes())
}

// header returns the header of a frame at 44.1 kHz that holds the audio.
func (a audio) header(number uint64) flactest.Header {
	size := len(a.channels[0]) - 1

	return flactest.Header{
		Stored: []byte{byte(size >> 8), byte(size)}, Number: number, BlockSize: flactest.BlockSize16,
		SampleRate: flactest.SampleRate44100, Channels: a.layout, BitDepth: depthCodes[a.bitDepth], Variable: false,
	}
}

// subframes encodes the audio as verbatim subframes.
func (a audio) subframes() []byte {
	channels := slices.Clone(a.channels)
	depths := slices.Repeat([]int{a.bitDepth}, len(channels))

	if a.layout >= flactest.LeftSide {
		left, right := channels[0], channels[1]
		side := make([]int64, len(left))
		mid := make([]int64, len(left))

		for at := range left {
			side[at] = left[at] - right[at]
			mid[at] = (left[at] + right[at]) >> 1
		}

		switch a.layout {
		case flactest.LeftSide:
			channels[1] = side
			depths[1]++
		case flactest.SideRight:
			channels[0] = side
			depths[0]++
		default:
			channels[0], channels[1] = mid, side
			depths[1]++
		}
	}

	subframes := make([]flactest.Subframe, 0, len(channels))
	for at, samples := range channels {
		subframes = append(subframes, flactest.Subframe{
			Samples: samples, Coefficients: nil, Partitions: nil, Type: flactest.Verbatim, BitDepth: depths[at],
			Wasted: 0, Precision: 0, Shift: 0,
		})
	}

	return flactest.Audio(subframes...)
}

// add puts a frame at the end.
func (m *madeStream) add(part audio, frame []byte) {
	m.frames = append(m.frames, frame)
	m.samples = append(m.samples, part.interleaved()...)
}

// from returns the bytes from a frame onward.
func (m *madeStream) from(index int) []byte {
	return slices.Concat(m.frames[index:]...)
}

// fixedStream returns a stream of 16-bit noise in frames of the same size.
func fixedStream(seed uint64, channels, frames, size int) *madeStream {
	// Without spare capacity, a slice past the last frame panics in place of giving empty ones.
	made := &madeStream{frames: make([][]byte, 0, frames), samples: nil}

	for number := range uint64(frames) {
		part := noise(seed<<32+number, channels, size, 16)

		made.add(part, part.frame(number))
	}

	return made
}

// seekTable builds the metadata of a stereo stream with a seek table.
func seekTable(points ...flactest.SeekPoint) []byte {
	var body []byte
	for _, point := range points {
		body = append(body, point.Bytes()...)
	}

	return fixedInfo(seekBlock, 0, flactest.Block{Type: flactest.TypeSeekTable, Last: true, Body: body})
}

// variableStream returns frames of many sizes whose numbers count samples.
func variableStream(marked bool) *madeStream {
	made := &madeStream{frames: nil, samples: nil}

	for at := range seekFrames {
		part := noise(uint64(at), 2, 100+at*7%seekBlock, 16)
		header := part.header(uint64(len(made.samples) / 2))
		header.Variable = marked

		made.add(part, header.Frame(part.subframes()))
	}

	return made
}

// fixedInfo builds the marker, the STREAMINFO block of a stereo stream with a fixed block size, and
// more blocks.
func fixedInfo(blockSize uint16, samples uint64, more ...flactest.Block) []byte {
	info := flactest.Block{Type: flactest.TypeStreamInfo, Last: true, Body: flactest.StreamInfo{
		Samples: samples, MinFrameSize: 0, MaxFrameSize: 0, SampleRate: 44100, MinBlockSize: blockSize,
		MaxBlockSize: blockSize, Channels: 1, BitDepth: 15, MD5: [16]byte{},
	}.Bytes()}

	return flactest.Stream(append([]flactest.Block{info}, more...)...)
}

// fixtures returns the contents of every audio file in testdata.
func fixtures(f *testing.F) [][]byte {
	f.Helper()

	var files [][]byte

	for _, pattern := range []string{"testdata/*.flac", "testdata/*.oga"} {
		names, err := filepath.Glob(pattern)
		require.NoError(f, err)
		require.NotEmpty(f, names)

		for _, name := range names {
			data, err := os.ReadFile(name)
			require.NoError(f, err)

			files = append(files, data)
		}
	}

	return files
}

// decodeGroups decodes at most limit groups, one at a time.
//
// It returns the index of each and their samples, and the error that ended the decode, if any.
func decodeGroups(decoder *Decoder, limit int) ([]int64, []int32, error) {
	var (
		indexes []int64
		samples []int32
	)

	for group := make([]int32, decoder.Info().Channels); len(indexes) < limit; {
		_, err := decoder.Read(group)
		if err != nil {
			return indexes, samples, err
		}

		// Only the frame after a long gap shows how far the position moves.
		indexes, samples = append(indexes, decoder.Position()-1), append(samples, group...)
	}

	return indexes, samples, nil
}

// bareStream returns a stereo stream of 15-bit noise whose frames leave the sample rate and the bit depth to
// STREAMINFO.
func bareStream(seed uint64, frames, size int) *madeStream {
	made := &madeStream{frames: nil, samples: nil}

	for number := range uint64(frames) {
		part := noise(seed<<32+number, 2, size, 15)
		header := part.header(number)
		header.SampleRate = 0

		made.add(part, header.Frame(part.subframes()))
	}

	return made
}

// damaged returns a copy of a frame with a wrong CRC-16.
func damaged(whole []byte) []byte {
	out := slices.Clone(whole)
	out[len(out)-1] ^= 1

	return out
}

// embedded returns the metadata of a stereo stream with other data in a block, and a block of padding after it.
func embedded(data, padding []byte) []byte {
	return fixedInfo(64, 0, flactest.Block{Type: flactest.TypeApplication, Body: append([]byte("test"), data...), Last: false},
		flactest.Block{Type: flactest.TypePadding, Body: padding, Last: true})
}

// openBoth opens a stream once with OpenStream, which gets it in pieces as from a network, and once with Open.
func openBoth(t *testing.T, stream []byte) []*Decoder {
	t.Helper()

	pieces := &hiccupFile{Reader: bytes.NewReader(stream), left: 0, size: readSize / 2}

	streamed, err := OpenStream(t.Context(), pieces)
	require.NoError(t, err)

	file, err := Open(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	return []*Decoder{streamed, file}
}

// streamInfo builds the marker and a STREAMINFO block of a stream whose block size can change.
func streamInfo(sampleRate uint32, channels, bitDepth int) []byte {
	return flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Last: true, Body: flactest.StreamInfo{
		Samples: 0, MinFrameSize: 0, MaxFrameSize: 0, SampleRate: sampleRate, MinBlockSize: 16, MaxBlockSize: 65535,
		Channels: byte(channels - 1), BitDepth: byte(bitDepth - 1), MD5: [16]byte{},
	}.Bytes()})
}

// play decodes a stream from where the decoder is.
func play(t *testing.T, decoder *Decoder) outcome {
	t.Helper()

	samples, end := readAll(t, decoder, 1000*decoder.Info().Channels)
	length, _ := decoder.Len()

	return outcome{end: end, samples: samples, info: decoder.Info(), stats: decoder.Stats(), length: length}
}

// readAll reads samples until an error, and returns both.
func readAll(t *testing.T, decoder *Decoder, size int) ([]int32, error) {
	t.Helper()

	var out []int32

	for buffer := make([]int32, size); ; {
		read, err := decoder.Read(buffer)
		out = append(out, buffer[:read]...)

		if err != nil {
			return out, err
		}

		require.Positive(t, read)
	}
}
