// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// maxExhaustive is the size of the largest frame that a fuzz target checks at every offset.
const maxExhaustive = 512

// FuzzParse checks that an accepted header's values lie in range, that every cut of it is short, and
// that bytes after it change nothing.
//
// The seed corpus holds a common header, the largest header, one that leaves values to STREAMINFO
// and one with a wrong CRC-8.
func FuzzParse(f *testing.F) {
	f.Add(cdHead.Bytes())
	f.Add(largestHead.Bytes())
	f.Add(flactest.Header{BlockSize: 1, Channels: flactest.LeftSide}.Bytes())
	f.Add([]byte{0xff, 0xf8, 0xc9, 0x18, 0x00, 0x00})

	f.Fuzz(func(t *testing.T, data []byte) {
		head, err := Parse(data)
		if err != nil {
			assert.Zero(t, head)

			return
		}

		require.GreaterOrEqual(t, head.Size, 6)
		require.LessOrEqual(t, head.Size, min(MaxHeaderSize, len(data)))
		assert.Positive(t, head.BlockSize)
		assert.LessOrEqual(t, head.BlockSize, MaxBlockSize)
		assert.Contains(t, []int{0, 8, 12, 16, 20, 24, 32}, head.BitDepth)
		assert.GreaterOrEqual(t, head.SampleRate, 0)
		assert.LessOrEqual(t, head.SampleRate, 655350)
		assert.Positive(t, head.Channels)
		assert.LessOrEqual(t, head.Channels, 8)
		assert.True(t, head.Decorrelation == Independent || head.Channels == 2)
		assert.GreaterOrEqual(t, head.FirstSample(MaxBlockSize), int64(0))

		if head.Variable {
			assert.Less(t, head.Number, int64(1<<36))
		} else {
			assert.Less(t, head.Number, int64(1<<31))
		}

		for cut := range head.Size {
			_, err = Parse(data[:cut])
			require.ErrorIs(t, err, ErrShortHeader, "cut to %d bytes", cut)
		}

		again, err := Parse(slices.Concat(data[:head.Size], []byte{0xff, 0xf8}))
		require.NoError(t, err)
		assert.Equal(t, head, again)
	})
}

// FuzzFind checks that Find returns the first header, and that a search of a longer window gives the
// same answer whether it starts at the beginning or where the first search stopped.
//
// The seed corpus holds a frame after other bytes and a window that ends inside a header.
func FuzzFind(f *testing.F) {
	f.Add(slices.Concat([]byte{0xff, 0xf8, 0x00}, cdHead.Bytes()), []byte{1, 2, 3})
	f.Add(cdHead.Bytes()[:3], cdHead.Bytes()[3:])

	f.Fuzz(func(t *testing.T, window, more []byte) {
		at, head, found := Find(window, nil)

		require.GreaterOrEqual(t, at, 0)
		require.LessOrEqual(t, at, len(window))

		for before := range at {
			_, err := Parse(window[before:])
			require.ErrorIs(t, err, ErrNoHeader, "offset %d", before)
		}

		longer := slices.Concat(window, more)
		longerAt, longerHead, longerFound := Find(longer, nil)

		if found {
			assert.Equal(t, at, longerAt)
			assert.Equal(t, head, longerHead)

			return
		}

		resumedAt, resumedHead, resumedFound := Find(longer[at:], nil)

		assert.Equal(t, longerAt, at+resumedAt)
		assert.Equal(t, longerHead, resumedHead)
		assert.Equal(t, longerFound, resumedFound)
	})
}

// FuzzSize checks that a frame's size is the first offset where its CRC-16 matches and another
// header starts.
//
// The seed corpus holds two frames, a frame with a header inside it and a frame alone.
func FuzzSize(f *testing.F) {
	nested := cdHead.Frame(slices.Concat([]byte{1}, cdHead.Bytes(), []byte{4, 5}))

	f.Add(slices.Concat(numbered(0, 10), numbered(1, 10)))
	f.Add(slices.Concat(nested, numbered(1, 10)))
	f.Add(numbered(0, 10))

	f.Fuzz(func(t *testing.T, window []byte) {
		size, ok := Size(window)
		if !ok {
			assert.Zero(t, size)

			return
		}

		require.Less(t, size, len(window))

		head, err := Parse(window)
		require.NoError(t, err)

		for end := head.Size + crc16Size; end <= size && size <= maxExhaustive; end++ {
			_, err := Parse(window[end:])
			ends := err == nil && CheckCRC(window[:end])

			assert.Equal(t, end == size, ends, "offset %d", end)
		}
	})
}
