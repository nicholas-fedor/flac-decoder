// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

// counter gives the samples 0, 1, 2 and so on up to its end, and then its error.
type counter struct {
	// after is what a read after the last sample gives.
	after error
	// next is the next sample.
	next int
	// end is the number of samples.
	end int
}

// Read gives the next samples.
func (c *counter) Read(dst []int32) (int, error) {
	if c.next == c.end {
		return 0, c.after
	}

	read := min(len(dst), c.end-c.next)
	for at := range read {
		dst[at] = int32(c.next + at)
	}

	c.next += read

	return read, nil
}

// TestReadAll checks that every sample is read up to the error, and that a reader that stops without one does not hold
// up the test.
func TestReadAll(t *testing.T) {
	t.Parallel()

	for after, want := range map[error]error{io.EOF: io.EOF, ErrBroken: ErrBroken, nil: io.ErrNoProgress} {
		samples, err := ReadAll((&counter{after: after, next: 0, end: 5}).Read, 3)
		assert.Equal(t, want, err)
		assert.Equal(t, []int32{0, 1, 2, 3, 4}, samples)
	}
}

// TestReadGroups checks the index of each group, and that the reads stop at the limit or at an error.
func TestReadGroups(t *testing.T) {
	t.Parallel()

	for limit, want := range map[int]error{2: nil, 9: io.EOF} {
		reader := &counter{after: io.EOF, next: 0, end: 6}
		count := min(limit, 3)

		indexes, samples, err := ReadGroups(reader.Read, func() int64 { return int64(reader.next / 2) }, 2, limit)
		assert.Equal(t, want, err)
		assert.Equal(t, []int64{0, 1, 2}[:count], indexes)
		assert.Equal(t, []int32{0, 1, 2, 3, 4, 5}[:2*count], samples)
	}
}
