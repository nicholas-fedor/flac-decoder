// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestEncodedFile walks the frames of a file that the reference encoder wrote.
//
// The frames follow each other with no byte between them, and their block sizes add up to the
// length of the audio.
func TestEncodedFile(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/tone.flac")
	require.NoError(t, err)

	at, first, found := frame.Find(data, nil)
	require.True(t, found)
	assert.Equal(t, 4096, first.BlockSize)

	var samples, frames int64

	for at < len(data) {
		head, err := frame.Parse(data[at:])
		require.NoError(t, err, "frame %d at %d", frames, at)

		assert.Equal(t, frames, head.Number)
		assert.Equal(t, samples, head.FirstSample(first.BlockSize))
		assert.Equal(t, 44100, head.SampleRate)
		assert.Equal(t, 2, head.Channels)
		assert.Equal(t, 16, head.BitDepth)
		assert.False(t, head.Variable)

		size, ok := frame.Size(data[at:])
		if !ok {
			size = len(data) - at
		}

		require.True(t, frame.CheckCRC(data[at:at+size]), "frame %d", frames)

		at += size
		samples += int64(head.BlockSize)
		frames++
	}

	assert.Equal(t, int64(6), frames)
	assert.Equal(t, int64(22050), samples)
}

// TestGrowingWindow finds the frames of a variable block size stream in a window that grows a byte
// at a time, as a network stream arrives.
func TestGrowingWindow(t *testing.T) {
	t.Parallel()

	blockSizes := []byte{99, 49, 199}
	stream := bytes.NewBuffer([]byte{0x00, 0xff, 0x12})

	var samples uint64

	for _, stored := range blockSizes {
		stream.Write(flactest.Header{
			Number: samples, BlockSize: flactest.BlockSize8, SampleRate: flactest.SampleRate44100,
			Stored: []byte{stored}, Variable: true,
		}.Frame(bytes.Repeat([]byte{stored}, 30)))
		samples += uint64(stored) + 1
	}

	var numbers []int64

	at := 0

	for end := range stream.Len() + 1 {
		skipped, head, found := frame.Find(stream.Bytes()[at:end], nil)
		at += skipped

		if found {
			numbers = append(numbers, head.FirstSample(0))
			at += head.Size
		}
	}

	assert.Equal(t, []int64{0, 100, 150}, numbers)
}
