// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// countedFile counts what is read from it.
type countedFile struct {
	*bytes.Reader

	// reads is the number of reads.
	reads int64
	// count is the number of bytes read.
	count int64
}

// Read reads and counts.
func (f *countedFile) Read(buffer []byte) (int, error) {
	read, err := f.Reader.Read(buffer)

	f.reads++

	f.count += int64(read)

	return read, err
}

// runFixtures runs a benchmark on each fixture.
func runFixtures(b *testing.B, run func(b *testing.B, data []byte)) {
	b.Helper()

	for _, name := range slices.Sorted(maps.Keys(fixtures)) {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				b.Fatal(err)
			}

			run(b, data)
		})
	}
}

// longFile builds the audio of a file of 28 minutes whose quiet and loud parts take very different numbers of
// bytes, and a seek point for every 10 seconds of it.
func longFile() ([]byte, []flactest.SeekPoint) {
	const (
		size   = 4096
		frames = 18000
		part   = 1000
		apart  = 10 * 44100 / size
	)

	var (
		bodies [2][]byte
		points []flactest.SeekPoint
	)

	// A channel of zeros takes 2 bits a sample in the quiet parts and 16 in the loud ones.
	for index, wasted := range []int{14, 0} {
		bodies[index] = flactest.Audio(flactest.Subframe{
			Samples: make([]int64, size), Coefficients: nil, Partitions: nil, Type: flactest.Verbatim, BitDepth: 16,
			Wasted: wasted, Precision: 0, Shift: 0,
		})
	}

	audio := make([]byte, 0, frames*size/2)

	for number := range uint64(frames) {
		header := flactest.Header{
			Stored: []byte{(size - 1) >> 8, (size - 1) & 0xff}, Number: number, BlockSize: flactest.BlockSize16,
			SampleRate: flactest.SampleRate44100, Channels: 0, BitDepth: flactest.BitDepth16, Variable: false,
		}

		if number%apart == 0 {
			points = append(points, flactest.SeekPoint{Sample: number * size, Offset: uint64(len(audio)), BlockSize: size})
		}

		// One part in six is loud.
		audio = append(audio, header.Frame(bodies[number/part%6/5])...)
	}

	return audio, points
}

// craftedFile builds a file of a few frames of a stream and many foreign ones. Each of these ends at the length in
// STREAMINFO, so it can be the end of the stream. There are nearly as many as Open tells apart.
func craftedFile() []byte {
	const (
		size   = 16
		total  = 9000
		large  = 4200
		start  = 5
		others = 252
	)

	// frame builds a frame in which every sample has the same value.
	frame := func(number uint64, blockSize, kind int, value int64) []byte {
		header := flactest.Header{
			Stored: []byte{byte((blockSize - 1) >> 8), byte(blockSize - 1)}, Number: number,
			BlockSize: flactest.BlockSize16, SampleRate: flactest.SampleRate44100, Channels: 0,
			BitDepth: flactest.BitDepth16, Variable: false,
		}

		return header.Frame(flactest.Audio(flactest.Subframe{
			Samples: slices.Repeat([]int64{value}, blockSize), Coefficients: nil, Partitions: nil, Type: kind,
			BitDepth: 16, Wasted: 0, Precision: 0, Shift: 0,
		}))
	}

	file := flactest.Stream(flactest.Block{Type: flactest.TypeStreamInfo, Last: true, Body: flactest.StreamInfo{
		Samples: total, MinFrameSize: 0, MaxFrameSize: 0, SampleRate: 44100, MinBlockSize: size, MaxBlockSize: size,
		Channels: 0, BitDepth: 15, MD5: [16]byte{},
	}.Bytes()})

	for number := range uint64(start) {
		file = append(file, frame(number, size, flactest.Constant, 1)...)
	}

	// These take so many bytes that no foreign stretch outweighs the frames before it.
	for number := range uint64(2) {
		file = append(file, frame(number*large, large, flactest.Verbatim, 2)...)
	}

	// The first of these has the number of the last frame of the stream, so Open has to compare the two.
	for index := range others {
		number := start - 1 + 2*index
		file = append(file, frame(uint64(number), total-size*number, flactest.Constant, int64(index))...)
	}

	return file
}

// BenchmarkRead measures decoding whole files, and how many times faster than real time that is.
func BenchmarkRead(b *testing.B) {
	runFixtures(b, func(b *testing.B, data []byte) {
		b.Helper()

		var played time.Duration

		for b.Loop() {
			decoder, err := flac.OpenStream(b.Context(), bytes.NewReader(data))
			if err != nil {
				b.Fatal(err)
			}

			info := decoder.Info()
			buffer := make([]int32, 4096*info.Channels)

			for err == nil {
				var read int

				read, err = decoder.Read(buffer)
				played += time.Duration(read/info.Channels) * time.Second / time.Duration(info.SampleRate)
			}

			if !errors.Is(err, io.EOF) {
				b.Fatal(err)
			}
		}

		b.ReportMetric(played.Seconds()/b.Elapsed().Seconds(), "x_realtime")
	})
}

// BenchmarkOpen measures opening a file, which includes finding its length.
func BenchmarkOpen(b *testing.B) {
	runFixtures(b, func(b *testing.B, data []byte) {
		b.Helper()

		for b.Loop() {
			_, err := flac.Open(b.Context(), bytes.NewReader(data))
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkOpenCrafted measures opening a file that is made to take long.
func BenchmarkOpenCrafted(b *testing.B) {
	data := craftedFile()

	for b.Loop() {
		_, err := flac.Open(b.Context(), bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSeek measures seeks in a long file, each with the decoding of one sample, and how much of the
// file they read. The file comes without a seek table and with one.
func BenchmarkSeek(b *testing.B) {
	audio, points := longFile()
	table := flactest.Stream(flactest.SeekTable(points...))

	// The last two cases have a seek table before the same audio.
	tests := []struct {
		name string
		data []byte
		// seconds is how far each seek goes. It goes on from the start at the end of the file.
		seconds int
	}{
		{"near", audio, 10},
		{"far", audio, 11 * 60},
		{"near-table", append(table, audio...), 10},
		{"far-table", append(table, audio...), 11 * 60},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			file := &countedFile{Reader: bytes.NewReader(tt.data), reads: 0, count: 0}

			decoder, err := flac.Open(b.Context(), file)
			if err != nil {
				b.Fatal(err)
			}

			length, _ := decoder.Len()
			step := int64(tt.seconds * decoder.Info().SampleRate)
			group := make([]int32, decoder.Info().Channels)
			target := int64(0)
			file.reads, file.count = 0, 0

			for b.Loop() {
				target = (target + step) % length

				err = decoder.Seek(b.Context(), target)
				if err != nil {
					b.Fatal(err)
				}

				_, err = decoder.Read(group)
				if err != nil {
					b.Fatal(err)
				}
			}

			b.ReportMetric(float64(file.reads)/float64(b.N), "reads/op")
			b.ReportMetric(float64(file.count)/float64(b.N), "read_B/op")
		})
	}
}
