// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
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

// countedFile counts the bytes that are read from it.
type countedFile struct {
	*bytes.Reader

	// count is the number of bytes read.
	count int64
}

// Read reads and counts.
func (f *countedFile) Read(buffer []byte) (int, error) {
	read, err := f.Reader.Read(buffer)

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

// longFile builds a file of 27 minutes whose quiet and loud parts take very different numbers of bytes.
//
// It has no seek table, so a seek has to search.
func longFile() []byte {
	const (
		size   = 4096
		frames = 18000
		part   = 1000
	)

	var bodies [2][]byte

	// A channel of zeros takes 2 bits a sample in the quiet parts and 16 in the loud ones.
	for index, wasted := range []int{14, 0} {
		bodies[index] = flactest.Audio(flactest.Subframe{
			Samples: make([]int64, size), Coefficients: nil, Partitions: nil, Type: flactest.Verbatim, BitDepth: 16,
			Wasted: wasted, Precision: 0, Shift: 0,
		})
	}

	file := make([]byte, 0, frames*size/2)

	for number := range uint64(frames) {
		header := flactest.Header{
			Stored: []byte{(size - 1) >> 8, (size - 1) & 0xff}, Number: number, BlockSize: flactest.BlockSize16,
			SampleRate: flactest.SampleRate44100, Channels: 0, BitDepth: flactest.BitDepth16, Variable: false,
		}

		// One part in six is loud.
		file = append(file, header.Frame(bodies[number/part%6/5])...)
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

// BenchmarkSeek measures seeks to places spread over a long file, each with the decoding of one
// sample, and how many bytes they read.
func BenchmarkSeek(b *testing.B) {
	file := &countedFile{Reader: bytes.NewReader(longFile()), count: 0}

	decoder, err := flac.Open(b.Context(), file)
	if err != nil {
		b.Fatal(err)
	}

	length, _ := decoder.Len()
	group := make([]int32, decoder.Info().Channels)
	target := int64(0)
	file.count = 0

	for b.Loop() {
		target = (target + length*5/13 + 1) % length

		err = decoder.Seek(b.Context(), target)
		if err != nil {
			b.Fatal(err)
		}

		_, err = decoder.Read(group)
		if err != nil {
			b.Fatal(err)
		}
	}

	b.ReportMetric(float64(file.count)/float64(b.N), "read_B/op")
}
