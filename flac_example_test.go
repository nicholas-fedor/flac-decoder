// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nicholas-fedor/flac-decoder"
)

// ExampleOpenStream decodes a stream and finds its loudest sample.
func ExampleOpenStream() {
	file, err := os.Open("testdata/stereo-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer file.Close()

	decoder, err := flac.OpenStream(context.Background(), file)
	if err != nil {
		fmt.Println(err)

		return
	}

	buffer := make([]int32, 4096*decoder.Info().Channels)
	samples := 0
	loudest := int32(0)

	for {
		read, err := decoder.Read(buffer)
		for _, sample := range buffer[:read] {
			loudest = max(loudest, sample, -sample)
		}

		samples += read

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			fmt.Println(err)

			return
		}
	}

	fmt.Println(samples, loudest)
	// Output:
	// 44100 19818
}

// ExampleDecoder_Info opens a file and prints its format.
func ExampleDecoder_Info() {
	file, err := os.Open("testdata/surround-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer file.Close()

	decoder, err := flac.Open(context.Background(), file)
	if err != nil {
		fmt.Println(err)

		return
	}

	info := decoder.Info()

	fmt.Printf("%d Hz, %d channels, %d bits\n", info.SampleRate, info.Channels, info.BitDepth)
	// Output: 48000 Hz, 6 channels, 16 bits
}

// ExampleDecoder_Read plays two files of different formats that come one after the other.
func ExampleDecoder_Read() {
	first, err := os.Open("testdata/stereo-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer first.Close()

	second, err := os.Open("testdata/surround-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer second.Close()

	decoder, err := flac.OpenStream(context.Background(), io.MultiReader(first, second))
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(decoder.Info())

	for buffer := make([]int32, 4096*decoder.Info().Channels); ; {
		_, err := decoder.Read(buffer)

		switch {
		case errors.Is(err, flac.ErrFormatChanged):
			fmt.Println(decoder.Info())
		case err != nil:
			fmt.Println(err)

			return
		default:
			// A program plays the samples here.
		}
	}
	// Output:
	// {44100 2 16}
	// {48000 6 16}
	// EOF
}

// ExampleDecoder_Seek opens a file, moves to its middle and decodes one sample of each channel.
func ExampleDecoder_Seek() {
	file, err := os.Open("testdata/stereo-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer file.Close()

	decoder, err := flac.Open(context.Background(), file)
	if err != nil {
		fmt.Println(err)

		return
	}

	length, _ := decoder.Len()

	err = decoder.Seek(context.Background(), length/2)
	if err != nil {
		fmt.Println(err)

		return
	}

	group := make([]int32, decoder.Info().Channels)

	_, err = decoder.Read(group)
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(length, decoder.Position(), group)
	// Output: 22050 11026 [-123 12985]
}

// ExampleDecoder_Stats decodes a file with a damaged byte and prints what the damage cost.
func ExampleDecoder_Stats() {
	data, err := os.ReadFile("testdata/stereo-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	data[len(data)/2] ^= 0xff

	decoder, err := flac.OpenStream(context.Background(), bytes.NewReader(data))
	if err != nil {
		fmt.Println(err)

		return
	}

	for buffer := make([]int32, 4096*decoder.Info().Channels); err == nil; {
		_, err = decoder.Read(buffer)
	}

	stats := decoder.Stats()

	fmt.Println(err)
	fmt.Printf("%d frames, %d resyncs, %d samples silenced\n", stats.Frames, stats.Resyncs, stats.Silenced)
	// Output:
	// EOF
	// 5 frames, 1 resyncs, 4096 samples silenced
}

// ExampleDecoder_StreamInfo opens a stream that cannot seek and prints the length that it declares.
func ExampleDecoder_StreamInfo() {
	file, err := os.Open("testdata/stereo-16.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	defer file.Close()

	decoder, err := flac.OpenStream(context.Background(), file)
	if err != nil {
		fmt.Println(err)

		return
	}

	info, ok := decoder.StreamInfo()
	if !ok || info.Samples == 0 {
		fmt.Println("unknown length")

		return
	}

	fmt.Printf("%.1f seconds\n", float64(info.Samples)/float64(decoder.Info().SampleRate))
	// Output: 0.5 seconds
}
