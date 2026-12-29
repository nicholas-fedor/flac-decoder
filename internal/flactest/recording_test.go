// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFixedRecording checks that the numbers of the frames count up, and that no two frames hold the same samples.
func TestFixedRecording(t *testing.T) {
	t.Parallel()

	made := FixedRecording(3, 2, 3, 20)
	first, last := Noise(3<<32, 2, 20, 16), Noise(3<<32+2, 2, 20, 16)

	assert.Equal(t, first.Frame(0), made.Frames[0])
	assert.Equal(t, last.Frame(2), made.Frames[2])
	assert.Len(t, made.Samples, 3*2*20)
	assert.Equal(t, last.Interleaved(), made.Samples[2*2*20:])
	assert.NotEqual(t, first, last)
}

// TestBareRecording checks that the frames leave the sample rate and the bit depth to STREAMINFO.
func TestBareRecording(t *testing.T) {
	t.Parallel()

	made := BareRecording(4, 2, 20)

	assert.Len(t, made.Samples, 2*2*20)

	for _, frame := range made.Frames {
		// The third byte ends with the sample rate bits, and the fourth one holds the bit depth bits before its last one.
		assert.Zero(t, frame[2]&0xf)
		assert.Zero(t, frame[3]&0xe)
	}
}

// TestVariableRecording checks that the numbers count samples, with the blocking strategy bit and without it.
func TestVariableRecording(t *testing.T) {
	t.Parallel()

	for marked, second := range map[bool]byte{true: 0xf9, false: 0xf8} {
		made := VariableRecording(marked)

		assert.Len(t, made.Frames, 300)

		for at, number := range []byte{0, 100} {
			assert.Equal(t, []byte{0xff, second}, made.Frames[at][:2])
			assert.Equal(t, number, made.Frames[at][4], "frame %d", at)
		}
	}
}

// TestRecordingPart checks the bytes of some frames, and those from one frame onward.
func TestRecordingPart(t *testing.T) {
	t.Parallel()

	made := &Recording{Frames: [][]byte{{1, 2}, {3}, {4, 5}}, Samples: nil}

	assert.Equal(t, []byte{3}, made.Part(1, 2))
	assert.Equal(t, []byte{3, 4, 5}, made.From(1))
	assert.Empty(t, made.From(3))
}

// TestCut checks that the last frame keeps what is left.
func TestCut(t *testing.T) {
	t.Parallel()

	size := func(audio []byte) (int, bool) { return int(audio[0]), int(audio[0]) < len(audio) }

	assert.Equal(t, [][]byte{{2, 0}, {1}, {9, 0}}, Cut([]byte{2, 0, 1, 9, 0}, size))
}

// TestDamaged checks that the CRC-16 of the copy is wrong and the frame stays whole.
func TestDamaged(t *testing.T) {
	t.Parallel()

	frame := Noise(1, 1, 16, 16).Frame(0)
	before := slices.Clone(frame)

	assert.NotZero(t, CRC16(Damaged(frame)))
	assert.Equal(t, before, frame)
}
