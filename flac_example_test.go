// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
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
