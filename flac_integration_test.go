// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// fixtures maps each file to its format. The reference encoder wrote their audio.
var fixtures = map[string]flac.Info{
	"mono-8.flac":          {SampleRate: 22050, Channels: 1, BitDepth: 8},
	"order-32.flac":        {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16.flac":       {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16-ffmpeg.oga": {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-16-flac.oga":   {SampleRate: 44100, Channels: 2, BitDepth: 16},
	"stereo-24.flac":       {SampleRate: 96000, Channels: 2, BitDepth: 24},
	"stereo-32.flac":       {SampleRate: 48000, Channels: 2, BitDepth: 32},
	"surround-16.flac":     {SampleRate: 48000, Channels: 6, BitDepth: 16},
}

// TestFixtures decodes each file to the MD5 that the encoder computed, once as a file and once as a
// stream that comes in small pieces.
func TestFixtures(t *testing.T) {
	t.Parallel()

	for name, info := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, err := os.Open(filepath.Join("testdata", name))
			require.NoError(t, err)

			defer file.Close()

			blocks, err := metadata.Read(file)
			require.NoError(t, err)

			decoder, err := flac.Open(t.Context(), file)
			require.NoError(t, err)
			assert.Equal(t, info, decoder.Info())

			declared, has := decoder.StreamInfo()
			assert.True(t, has)
			assert.Equal(t, blocks.StreamInfo, declared)

			sum, count, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
			require.NoError(t, err)
			assert.Equal(t, blocks.StreamInfo.MD5, sum)
			assert.Equal(t, blocks.StreamInfo.Samples, count)

			_, err = file.Seek(0, io.SeekStart)
			require.NoError(t, err)

			decoder, err = flac.OpenStream(t.Context(), iotest.HalfReader(file))
			require.NoError(t, err)

			sum, _, err = flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
			require.NoError(t, err)
			assert.Equal(t, blocks.StreamInfo.MD5, sum)
			assert.Zero(t, decoder.Stats().Resyncs)
		})
	}
}

// TestStreamInfo checks that a decoder gives STREAMINFO as the stream declares it, natively and in Ogg. The frames have
// another format and another length, and a second stream follows.
func TestStreamInfo(t *testing.T) {
	t.Parallel()

	const (
		size   = 80
		frames = 6
	)

	made, second := flactest.FixedRecording(31, 1, frames, size), flactest.FixedRecording(32, 1, frames, size)
	ogg := flactest.OggStream{Segments: 100, Serial: flactest.FLACSerial}
	next := flactest.FixedInfo(size, frames*size)

	declared := metadata.StreamInfo{
		Samples: 0, MinBlockSize: size, MaxBlockSize: size, SampleRate: 44100, Channels: 2, BitDepth: 16,
	}

	long := declared
	long.Samples = 5000

	// Each case gives what the first stream declares, or the zero StreamInfo when it has no STREAMINFO.
	tests := []struct {
		name string
		want metadata.StreamInfo
	}{
		{"a length", long},
		{"no length", declared},
		{"no STREAMINFO", metadata.StreamInfo{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			head := flactest.FixedInfo(size, uint64(tt.want.Samples))
			pages := ogg.Pages(head, made.Frames...)

			if tt.want.Channels == 0 {
				head, pages = nil, pages[1:]
			}

			for name, data := range map[string][]byte{
				"native": slices.Concat(head, made.From(0), next, second.From(0)),
				"ogg":    slices.Concat(slices.Concat(pages, ogg.Pages(next, second.Frames...))...),
			} {
				opened, err := flac.Open(t.Context(), bytes.NewReader(data))
				require.NoError(t, err, name)

				streamed, err := flac.OpenStream(t.Context(), iotest.OneByteReader(bytes.NewReader(data)))
				require.NoError(t, err, name)

				for _, decoder := range []*flac.Decoder{opened, streamed} {
					samples, err := flactest.ReadAll(decoder.Read, 1000)
					require.Equal(t, io.EOF, err, name)
					assert.Len(t, samples, 2*frames*size, name)
					assert.Equal(t, 1, decoder.Info().Channels, name)

					got, has := decoder.StreamInfo()
					assert.Equal(t, tt.want.Channels > 0, has, name)
					assert.Equal(t, tt.want, got, name)
				}
			}
		})
	}
}

// TestLaterMetadata checks that whole frames in the metadata of a second stream do not play. The real frames of that
// stream leave their sample rate to its STREAMINFO.
func TestLaterMetadata(t *testing.T) {
	t.Parallel()

	const size = 80

	first, second := flactest.FixedRecording(1, 2, 20, size), flactest.BareRecording(2, 20, size)
	hidden := slices.Concat([]byte("test"), first.Part(3, 6), flactest.FixedRecording(3, 1, 20, size).Part(0, 3))
	heads := [][]byte{
		flactest.FixedInfo(size, 20*size),
		flactest.VariableInfo(48000, 2, 15, flactest.Block{Type: flactest.TypeApplication, Body: hidden, Last: false}),
	}

	pages := flactest.OggStream{Segments: 3, Serial: flactest.FLACSerial}

	for name, data := range map[string][]byte{
		"native": slices.Concat(heads[0], first.From(0), heads[1], second.From(0)),
		"ogg":    slices.Concat(append(pages.Pages(heads[0], first.Frames...), pages.Pages(heads[1], second.Frames...)...)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opened, err := flac.Open(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)

			streamed, err := flac.OpenStream(t.Context(), iotest.OneByteReader(bytes.NewReader(data)))
			require.NoError(t, err)

			for _, decoder := range []*flac.Decoder{opened, streamed} {
				samples, err := flactest.ReadAll(decoder.Read, 100)
				require.Equal(t, flac.ErrFormatChanged, err)
				assert.Equal(t, first.Samples, samples)
				assert.Equal(t, 48000, decoder.Info().SampleRate)

				samples, err = flactest.ReadAll(decoder.Read, 100)
				require.Equal(t, io.EOF, err)
				assert.Equal(t, second.Samples, samples)
			}
		})
	}
}

// TestFormatChanges plays files of different formats that follow each other, and compares the audio of each with the MD5
// that its encoder computed. A seek then goes back into the first one.
func TestFormatChanges(t *testing.T) {
	t.Parallel()

	for name, files := range map[string][]string{
		"native": {"stereo-16.flac", "mono-8.flac", "stereo-24.flac", "surround-16.flac"},
		"ogg":    {"stereo-16-flac.oga", "surround-16.flac"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var data []byte

			declared := make([]metadata.StreamInfo, len(files))

			for at, file := range files {
				contents, err := os.ReadFile(filepath.Join("testdata", file))
				require.NoError(t, err)

				blocks, err := metadata.Read(bytes.NewReader(contents))
				require.NoError(t, err)

				if name == "ogg" && at > 0 {
					contents = inOgg(t, contents)
				}

				data, declared[at] = append(data, contents...), blocks.StreamInfo
			}

			opened, err := flac.Open(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)

			length, _ := opened.Len()
			assert.Equal(t, declared[0].Samples, length)

			streamed, err := flac.OpenStream(t.Context(), iotest.HalfReader(bytes.NewReader(data)))
			require.NoError(t, err)

			for _, decoder := range []*flac.Decoder{opened, streamed} {
				for at, want := range declared {
					info := decoder.Info()
					assert.Equal(t, fixtures[files[at]], info)
					assert.Zero(t, decoder.Position())

					got, _ := decoder.StreamInfo()
					assert.Equal(t, want, got)

					sum, _, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
					assert.Equal(t, want.MD5, sum, files[at])

					if at < len(declared)-1 {
						require.Equal(t, flac.ErrFormatChanged, err)
					} else {
						require.NoError(t, err)
					}
				}

				assert.Zero(t, decoder.Stats().Silenced)

				// The metadata of every later file lies between two frames.
				assert.Equal(t, int64(len(files)-1), decoder.Stats().Resyncs)
			}

			require.NoError(t, opened.Seek(t.Context(), length/2))
			assert.Equal(t, fixtures[files[0]], opened.Info())
			assert.Equal(t, length/2, opened.Position())
		})
	}
}

// inOgg puts a native file into Ogg.
//
// Parameters:
//   - t: the test.
//   - file: the contents of the file.
//
// Returns:
//   - []byte: the pages.
func inOgg(t *testing.T, file []byte) []byte {
	t.Helper()

	audio := bytes.NewReader(file)

	_, err := metadata.Read(audio)
	require.NoError(t, err)

	start := len(file) - audio.Len()

	return slices.Concat(flactest.OggStream{Segments: 20, Serial: flactest.LaterSerial}.Pages(file[:start], flactest.Cut(file[start:], frame.Size)...)...)
}

// TestFixtureSeeks seeks through each file, which holds a seek table of the reference encoder or none,
// and compares the samples with those of a whole decode.
func TestFixtureSeeks(t *testing.T) {
	t.Parallel()

	for name, info := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, err := os.Open(filepath.Join("testdata", name))
			require.NoError(t, err)

			defer file.Close()

			decoder, err := flac.Open(t.Context(), file)
			require.NoError(t, err)

			length, known := decoder.Len()
			require.True(t, known)

			whole := make([]int32, length*int64(info.Channels))

			read, err := decoder.Read(whole)
			require.NoError(t, err)
			require.Len(t, whole, read)

			for target := length; target >= 0; target -= length / 23 {
				require.NoError(t, decoder.Seek(t.Context(), target))
				assert.Equal(t, target, decoder.Position())

				rest := whole[target*int64(info.Channels):]
				got := make([]int32, min(len(rest), 5000*info.Channels))

				_, err = decoder.Read(got)
				if len(got) > 0 {
					require.NoError(t, err)
				}

				assert.Equal(t, rest[:len(got)], got)
			}
		})
	}
}

// TestFixtureDamagedEnd changes one byte near the end of a file at a time. The file ends with io.EOF whenever it gives as
// many samples as before, also after a seek. When the damage hides the last frame, samples are missing and the error says
// so.
func TestFixtureDamagedEnd(t *testing.T) {
	t.Parallel()

	const (
		// length is the number of samples in the file.
		length = 8820
		// audio is the number of bytes in the last frame after its header.
		audio = 213
	)

	whole, err := os.ReadFile(filepath.Join("testdata", "mono-8.flac"))
	require.NoError(t, err)

	for at := len(whole) - 300; at < len(whole); at++ {
		data := bytes.Clone(whole)
		data[at] ^= 0x55

		streamed, err := flac.OpenStream(t.Context(), bytes.NewReader(data))
		require.NoError(t, err)

		samples, err := flactest.ReadAll(streamed.Read, 4096)

		want := io.EOF
		if len(samples) < length {
			want = io.ErrUnexpectedEOF
		}

		assert.Equal(t, want, err, "byte %d", at)

		if at >= len(whole)-audio {
			assert.Len(t, samples, length, "byte %d", at)
		}

		opened, err := flac.Open(t.Context(), bytes.NewReader(data))
		require.NoError(t, err)

		end, _ := opened.Len()

		for _, target := range []int64{end, end - 1, 0} {
			require.NoError(t, opened.Seek(t.Context(), target))

			rest, err := flactest.ReadAll(opened.Read, 4096)
			assert.Equal(t, want, err, "byte %d from sample %d", at, target)
			assert.True(t, slices.Equal(samples[target:], rest), "byte %d from sample %d", at, target)
		}
	}
}

// TestRepeatCut checks a stream that repeats frames and is cut in its last one. Only Open can tell that no other stream
// has started, so that the silence for that frame completes the length in STREAMINFO.
func TestRepeatCut(t *testing.T) {
	t.Parallel()

	const size = 80

	made := flactest.FixedRecording(29, 2, 6, size)
	data := slices.Concat(flactest.FixedInfo(size, 6*size), made.Part(0, 4), made.Part(2, 5), made.Frames[5][:100])

	streamed, err := flac.OpenStream(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	opened, err := flac.Open(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	for decoder, want := range map[*flac.Decoder]error{streamed: io.ErrUnexpectedEOF, opened: io.EOF} {
		_, err = flactest.ReadAll(decoder.Read, 1000)
		assert.Equal(t, want, err)
		assert.EqualValues(t, 6*size, decoder.Position())
		assert.EqualValues(t, size, decoder.Stats().Silenced)
	}
}
