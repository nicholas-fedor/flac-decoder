// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame_test

import (
	"fmt"
	"os"

	"github.com/nicholas-fedor/flac-decoder/frame"
)

// ExampleParse parses the header of a frame of 16-bit stereo.
func ExampleParse() {
	head, err := frame.Parse([]byte{0xff, 0xf8, 0xc9, 0x18, 0x00, 0xc2})
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Printf("%d Hz, %d channels, %d bits\n", head.SampleRate, head.Channels, head.BitDepth)
	fmt.Printf("%d samples in frame %d\n", head.BlockSize, head.Number)
	// Output:
	// 44100 Hz, 2 channels, 16 bits
	// 4096 samples in frame 0
}

// ExampleFind finds the first frame of a stream after bytes that are not audio.
func ExampleFind() {
	stream := append([]byte("junk"), 0xff, 0xf8, 0xc9, 0x18, 0x00, 0xc2)

	at, head, found := frame.Find(stream, nil)

	fmt.Println(at, head.BlockSize, found)
	// Output: 4 4096 true
}

// ExampleSize counts the frames of a file without decoding them.
func ExampleSize() {
	data, err := os.ReadFile("testdata/tone.flac")
	if err != nil {
		fmt.Println(err)

		return
	}

	at, _, _ := frame.Find(data, nil)
	frames := 0

	for {
		size, ok := frame.Size(data[at:])
		if !ok {
			break
		}

		at += size
		frames++
	}

	// The last frame has no header after it.
	if frame.CheckCRC(data[at:]) {
		frames++
	}

	fmt.Println(frames)
	// Output: 6
}
