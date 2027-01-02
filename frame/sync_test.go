// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// numbered returns a frame of cdHead with a number and a number of audio bytes.
func numbered(number uint64, size int) []byte {
	head := cdHead
	head.Number = number

	return head.Frame(bytes.Repeat([]byte{0x5a}, size))
}

// TestFind covers headers after other bytes, false sync codes, the accept filter and windows that
// end inside a header.
func TestFind(t *testing.T) {
	t.Parallel()

	mono := flactest.Header{BlockSize: 12, SampleRate: 9}.Frame(make([]byte, 20))
	stereo := numbered(0, 10)
	isStereo := func(h Header) bool { return h.Channels == 2 }

	// at is where the header starts, or where the search of a longer window starts again.
	tests := []struct {
		name   string
		window []byte
		accept func(Header) bool
		at     int
		found  bool
	}{
		{name: "at the start", window: stereo, at: 0, found: true},
		{name: "after other bytes", window: slices.Concat([]byte{0x00, 0x11, 0xff}, stereo), at: 3, found: true},
		{name: "after a false sync code", window: slices.Concat([]byte{0xff, 0xf8, 0xc9, 0x18, 0, 0}, stereo), at: 6, found: true},
		{name: "after a header that is not accepted", window: slices.Concat(mono, stereo), accept: isStereo, at: 28, found: true},
		{name: "none accepted", window: mono, accept: isStereo, at: 28},
		{name: "window ends inside the header", window: slices.Concat([]byte{0x00}, stereo[:5]), at: 1},
		{name: "window ends after a possible sync byte", window: []byte{0x00, 0x00, 0xff}, at: 2},
		{name: "no sync byte", window: make([]byte, 16), at: 16},
		{name: "empty", window: nil, at: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			at, head, found := Find(tt.window, tt.accept)

			assert.Equal(t, tt.at, at)
			assert.Equal(t, tt.found, found)

			if found {
				want, err := Parse(tt.window[at:])
				require.NoError(t, err)
				assert.Equal(t, want, head)
			} else {
				assert.Zero(t, head)
			}
		})
	}
}

// TestSize covers frames that end at a header, headers inside a frame, and windows that do not hold
// the end of a frame.
func TestSize(t *testing.T) {
	t.Parallel()

	first, second := numbered(0, 40), numbered(1, 30)
	nested := cdHead.Frame(slices.Concat([]byte{1, 2, 3}, cdHead.Bytes(), []byte{4, 5}))
	damaged := slices.Clone(first)
	damaged[20] ^= 1

	// size is the size of the frame that the window starts with. It is 0 without a whole frame there and a header after
	// it.
	tests := []struct {
		name   string
		window []byte
		size   int
		ok     bool
	}{
		{name: "two frames", window: slices.Concat(first, second), size: len(first), ok: true},
		{name: "header inside the frame", window: slices.Concat(nested, second), size: len(nested), ok: true},
		{name: "smallest frame", window: slices.Concat(cdHead.Frame(nil), second), size: 8, ok: true},
		{name: "last frame", window: second},
		{name: "window ends inside the next header", window: slices.Concat(first, second[:5])},
		{name: "damaged frame", window: slices.Concat(damaged, second, first)},
		{name: "no header", window: slices.Concat([]byte{0}, first, second)},
		{name: "header alone", window: cdHead.Bytes()},
		{name: "empty", window: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			size, ok := Size(tt.window)

			assert.Equal(t, tt.size, size)
			assert.Equal(t, tt.ok, ok)
		})
	}
}
