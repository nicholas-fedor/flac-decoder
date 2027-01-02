// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// numbered returns the header of a frame.
func numbered(number int64, blockSize int, variable bool) frame.Header {
	return frame.Header{
		Number: number, SampleRate: 44100, BlockSize: blockSize, Channels: 2, BitDepth: 16, Size: 8,
		Decorrelation: frame.Independent, Variable: variable,
	}
}

// TestPosition follows the numbers of frames in a row and checks what each one says of the samples
// before it.
func TestPosition(t *testing.T) {
	t.Parallel()

	// met is a frame, the samples missing before it and the index after it.
	type met struct {
		number        int64
		blockSize     int
		missing, next int64
	}

	// smallest and largest are the block sizes in STREAMINFO. start is the sample that the stream starts at, or Unknown
	// when it is joined midway.
	tests := []struct {
		name     string
		variable bool
		smallest int
		largest  int
		start    int64
		frames   []met
	}{
		{"fixed", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {4, 100, 200, 500}, {5, 7, 0, 507}}},
		{"variable", true, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable", false, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable without STREAMINFO", false, 0, 0, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {170, 30, 20, 200}}},
		{"old variable above 31 bits", false, 16, 100, Unknown, []met{{1<<31 - 100, 100, 0, 1 << 31}, {1 << 31, 50, 0, 1<<31 + 50}, {1<<31 + 70, 30, 20, 1<<31 + 100}}},
		{"old variable joined above 31 bits", false, 0, 0, Unknown, []met{{1 << 31, 100, 0, 1<<31 + 100}, {1<<31 + 100, 50, 0, 1<<31 + 150}}},
		{"first frame lost", false, 100, 100, 0, []met{{1, 100, 100, 200}, {2, 100, 0, 300}}},
		{"only the last frame", false, 100, 100, 0, []met{{3, 40, 300, 340}}},
		{"joined", false, 0, 0, Unknown, []met{{7, 100, 0, 800}, {8, 100, 0, 900}, {10, 100, 100, 1100}}},
		{"wrong STREAMINFO", false, 20, 20, 0, []met{{0, 100, 0, 100}, {2, 100, 100, 300}}},
		{"wrong STREAMINFO when joined", false, 200, 200, Unknown, []met{{7, 100, 0, 1500}, {8, 100, 0, 900}}},
		{"frame numbers that STREAMINFO denies", false, 16, 100, 0, []met{{0, 100, 0, 100}, {3, 100, 200, 400}}},
		{"blocks of one sample", false, 1, 1, 0, []met{{0, 1, 0, 1}, {1, 1, 0, 2}, {5, 1, 3, 6}}},
		{"numbers that start again", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {0, 30, 0, 30}, {1, 30, 0, 60}, {3, 30, 30, 120}}},
		{"numbers that start again midway", false, 100, 100, 0, []met{{8, 100, 800, 900}, {9, 100, 0, 1000}, {4, 30, 0, 430}, {5, 30, 0, 180}, {7, 30, 30, 240}}},
		{"last frame twice", false, 100, 100, 0, []met{{0, 100, 0, 100}, {1, 100, 0, 200}, {2, 40, 0, 240}, {2, 40, 0, 240}}},
		{"old variable frame twice", false, 16, 100, 0, []met{{0, 100, 0, 100}, {100, 50, 0, 150}, {100, 50, 0, 150}, {150, 30, 0, 180}, {200, 9, 20, 209}}},
		{"gap as long as a block", false, 16, 16, 0, []met{{0, 16, 0, 16}, {16, 16, 0, 32}, {17, 16, 0, 288}, {20, 16, 32, 336}}},
		{"later gap as long as a block", false, 16, 16, 0, []met{{0, 16, 0, 16}, {1, 16, 0, 32}, {17, 16, 240, 288}, {18, 16, 0, 304}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				stands Position
				info   metadata.StreamInfo
			)

			info.MinBlockSize, info.MaxBlockSize = tt.smallest, tt.largest

			stands.MoveTo(tt.start)
			stands.Guess(numbered(tt.frames[0].number, tt.frames[0].blockSize, tt.variable), info)

			for _, want := range tt.frames {
				header := numbered(want.number, want.blockSize, tt.variable)
				if stands.Step.Restarts(stands.Last, header) {
					stands.restart(header)
				}

				// There are always bytes enough for the missing frames.
				missing := stands.Pass(header, 1<<20, 0)
				assert.Equal(t, want, met{want.number, want.blockSize, missing, stands.Next})
			}
		})
	}
}

// TestChange checks where a position stands before a frame of another format, and what its number then counts.
func TestChange(t *testing.T) {
	t.Parallel()

	var none metadata.StreamInfo

	info := metadata.StreamInfo{Channels: 1, Samples: 5000, MinBlockSize: 30, MaxBlockSize: 30, MaxFrameSize: 70}

	// Each case has the frame of another format after 100 samples in blocks of 20. The rest is what then holds.
	for name, tt := range map[string]struct {
		header   frame.Header
		info     metadata.StreamInfo
		next     int64
		step     Numbering
		followed bool
	}{
		"numbers go on":                     {numbered(5, 20, false), info, 100, 20, false},
		"a gap":                             {numbered(40, 20, false), info, 800, 20, false},
		"another stream":                    {numbered(0, 30, false), info, 0, 30, true},
		"another stream without STREAMINFO": {numbered(0, 30, false), none, 0, 30, true},
		"without its first frames":          {numbered(2, 30, false), info, 60, 30, true},
		"its last short block":              {numbered(2, 10, false), info, 60, 30, true},
		"sample numbers":                    {numbered(70, 30, true), info, 70, 30, true},
		"old sample numbers":                {numbered(3, 30, false), metadata.StreamInfo{MinBlockSize: 16, MaxBlockSize: 30}, 3, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			before := Scope{Total: 900, Largest: 20, LargestFrame: 60}
			stands := Position{Scope: before, Last: numbered(4, 20, false), Next: 100, Step: 20, Settled: true}

			stands.Change(tt.header, tt.info)

			// Another stream has lengths of its own, or none that are known.
			if tt.followed {
				before.Describe(tt.info)
			}

			assert.Equal(t, before, stands.Scope)

			assert.Equal(t, tt.next, stands.Next)
			assert.Equal(t, tt.step, stands.Step)
			assert.Equal(t, tt.followed, stands.Followed)
			assert.Zero(t, stands.Last)
			assert.Zero(t, stands.Pass(tt.header, 0, 1), "silence before the frame")
		})
	}
}

// TestKeep checks that a move goes back to what the numbers counted at the last Keep, and that before any the step stays.
func TestKeep(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 80, Settled: true}

	stands.MoveTo(0)
	assert.Equal(t, Numbering(80), stands.Step)
	assert.False(t, stands.Final())

	stands.Keep()
	stands.restart(numbered(0, 20, false))
	assert.Equal(t, Numbering(20), stands.Step)
	assert.False(t, stands.Settled)

	stands.MoveTo(0)
	assert.Equal(t, Numbering(80), stands.Step)
	assert.True(t, stands.Settled)
	assert.True(t, stands.Final())
}

// TestSettle checks what the numbers of two frames show, and whether the two can be in a row.
func TestSettle(t *testing.T) {
	t.Parallel()

	// inRow reports whether the two frames can be in a row. step and settled are what their numbers then show.
	for name, test := range map[string]struct {
		header  frame.Header
		step    Numbering
		settled bool
		inRow   bool
	}{
		"the next number":           {numbered(6, 80, false), 80, true, true},
		"most of a block further":   {numbered(84, 80, false), 80, true, true},
		"a block further":           {numbered(85, 80, false), 1, false, true},
		"more than a block further": {numbered(86, 80, false), 7, false, false},
		"the same number":           {numbered(5, 80, false), 7, false, true},
		"a marked frame":            {numbered(6, 80, true), 7, false, true},
		"a marked one far away":     {numbered(86, 80, true), 7, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Last: numbered(5, 80, false), Step: 7}

			assert.Equal(t, test.inRow, stands.Settle(test.header))
			assert.Equal(t, test.step, stands.Step)
			assert.Equal(t, test.settled, stands.Settled)
		})
	}
}

// TestStandAfter checks that the frame after the one given lacks nothing before it, whatever came before.
func TestStandAfter(t *testing.T) {
	t.Parallel()

	stands := Position{Step: 1, Settled: true}

	stands.Miss(numbered(3, 80, false), 0)
	stands.StandAfter(numbered(9, 80, false), 80)
	assert.Equal(t, int64(800), stands.Next)
	assert.Zero(t, stands.Finish())

	stands.StandAfter(numbered(9, 80, false), 80)
	assert.Zero(t, stands.Pass(numbered(10, 80, false), 0, 100))
}

// TestStepBack checks when a frame that goes back starts another stream. It does so after the limit, or with the number 0
// while nothing has shown the limit to be the end. Any other one is a repeat, which leaves the step as it is.
func TestStepBack(t *testing.T) {
	t.Parallel()

	// number is that of the frame that goes back, and end is the offset right before it.
	for name, test := range map[string]struct {
		number, end int64
		surveyed    bool
		want        Position
	}{
		"a repeat":             {3, 500, false, Position{Step: 80, Settled: true}},
		"after the limit":      {3, 900, false, Position{Step: 80, Followed: true}},
		"0 before the limit":   {0, 500, false, Position{Step: 20, Followed: true}},
		"0 before a sure end":  {0, 500, true, Position{Step: 80, Settled: true}},
		"0 after the sure end": {0, 900, true, Position{Step: 20, Followed: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stands := Position{Limit: Place{Offset: 900, Sample: 800}, Found: 80, proven: true, Surveyed: test.surveyed}

			stands.StandAfter(numbered(5, 80, false), 80)
			stands.Miss(numbered(7, 80, false), 0)
			assert.Equal(t, int64(2*80), stands.StepBack(numbered(test.number, 20, false), test.end))

			assert.True(t, stands.Broken)
			assert.Zero(t, stands.Last)
			assert.Equal(t, int64(8*80), stands.Next)
			assert.Equal(t, test.want.Step, stands.Step)
			assert.Equal(t, test.want.Settled, stands.Settled)
			assert.Equal(t, test.want.Followed, stands.Followed)
		})
	}
}
