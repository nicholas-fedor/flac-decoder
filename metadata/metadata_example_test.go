// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// ExampleRead reads the tags and the pictures of a file, and steps over its other blocks.
func ExampleRead() {
	file, err := os.Open("testdata/tagged.flac")
	if err != nil {
		fmt.Println(err)

		return
	}
	defer file.Close()

	blocks, err := metadata.Read(file, metadata.TypeVorbisComment, metadata.TypePicture)
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(blocks.VorbisComment.Get("title"))
	fmt.Println(blocks.VorbisComment.Values("artist"))

	for _, picture := range blocks.Pictures {
		if picture.Type == metadata.PictureFrontCover {
			fmt.Printf("%s, %d by %d\n", picture.MediaType, picture.Width, picture.Height)
		}
	}
	// Output:
	// Tone
	// [First Artist Second Artist]
	// image/png, 16 by 16
}

// ExampleRead_format reads the format and the length of a file.
func ExampleRead_format() {
	file, err := os.Open("testdata/tagged.flac")
	if err != nil {
		fmt.Println(err)

		return
	}
	defer file.Close()

	blocks, err := metadata.Read(file, metadata.TypeStreamInfo)
	if err != nil {
		fmt.Println(err)

		return
	}

	info := blocks.StreamInfo

	fmt.Printf("%d Hz, %d channels, %d bits\n", info.SampleRate, info.Channels, info.BitDepth)
	fmt.Printf("%.1f seconds\n", float64(info.Samples)/float64(info.SampleRate))
	// Output:
	// 44100 Hz, 2 channels, 16 bits
	// 1.0 seconds
}

// ExampleParsePicture parses a picture that the tags of an Ogg file hold in base64.
func ExampleParsePicture() {
	const field = "AAAAAwAAAAlpbWFnZS9wbmcAAAAAAAAAEAAAABAAAAAYAAAAAAAAAASJUE5H"

	body, err := base64.StdEncoding.DecodeString(field)
	if err != nil {
		fmt.Println(err)

		return
	}

	picture, err := metadata.ParsePicture(body)
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(picture.MediaType, picture.Width, bytes.HasPrefix(picture.Data, []byte("\x89PNG")))
	// Output: image/png 16 true
}
