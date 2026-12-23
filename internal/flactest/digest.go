// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"crypto/md5" //nolint:gosec // STREAMINFO holds an MD5.
	"errors"
	"io"
	"slices"
)

// digestGroups is the number of samples per channel that Digest asks for at a time.
const digestGroups = 4096

// Digest reads interleaved samples to the end and takes the MD5 that STREAMINFO would hold.
//
// Parameters:
//   - read: reads samples like the Read method of a decoder.
//   - channels: the number of channels.
//   - bitDepth: the number of bits in a sample.
//
// Returns:
//   - [md5.Size]byte: the MD5 of the samples read, also after an error.
//   - int64: the number of samples per channel.
//   - error: an error of read other than [io.EOF].
func Digest(read func(dst []int32) (int, error), channels, bitDepth int) ([md5.Size]byte, int64, error) {
	hash := md5.New() //nolint:gosec // STREAMINFO holds an MD5.
	buffer := slices.Repeat([]int32{0}, digestGroups*channels)

	var (
		pcm    []byte
		groups int64
	)

	for {
		count, err := read(buffer)

		pcm = appendPCM(pcm[:0], buffer[:count], bitDepth)

		groups += int64(count / channels)

		_, _ = hash.Write(pcm)

		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}

			return [md5.Size]byte(hash.Sum(nil)), groups, err
		}
	}
}

// appendPCM appends samples as the bytes that the MD5 is taken over.
//
// Parameters:
//   - out: where the bytes go.
//   - samples: the samples.
//   - bitDepth: the number of bits in a sample.
//
// Returns:
//   - []byte: the bytes, which hold each sample in the fewest bytes, the lowest byte first.
func appendPCM(out []byte, samples []int32, bitDepth int) []byte {
	size := (bitDepth + byteBits - 1) / byteBits

	for _, sample := range samples {
		for at := range size {
			out = append(out, byte(sample>>(at*byteBits))) //nolint:gosec // The low byte is wanted.
		}
	}

	return out
}
