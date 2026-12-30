// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package bits

import (
	"io"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// newReader returns a reader that starts with no bytes and gets a chunk at a time.
func newReader(data []byte, chunk int) *Reader {
	reader := new(Reader)
	reader.Reset(nil, 0, &flactest.Source{Data: data, Size: chunk})

	return reader
}

// TestReader reads every kind of number from one run of bits, whatever the size of the chunks.
func TestReader(t *testing.T) {
	t.Parallel()

	var data flactest.Bits

	data.Unsigned(0x5a, 7)
	data.Unary(0)
	data.Unary(200)
	data.Unsigned(math.MaxInt32, 31)
	data.Signed(-1<<32, 33)
	data.Signed(1<<32-1, 33)

	rice := []int64{0, -1, 1, 5000, -70, 1<<31 - 1, -1 << 31}
	for _, number := range rice {
		data.Rice(number, 14)
	}

	data.Rice(-130, 0)
	data.Rice(1<<31-1, 30)
	data.Unsigned(3, 2)

	for _, chunk := range []int{1, 3, 8, 1 << 20} {
		reader := newReader(data.Bytes(), chunk)

		assert.Equal(t, 0x5a, reader.Unsigned(7))
		assert.Equal(t, 0, reader.Unary())
		assert.Equal(t, 200, reader.Unary())
		assert.Equal(t, 0, reader.Unsigned(0))
		assert.Equal(t, math.MaxInt32, reader.Unsigned(31))

		numbers := make([]int64, 2)
		reader.Signed(numbers, 33)
		assert.Equal(t, []int64{-1 << 32, 1<<32 - 1}, numbers)

		numbers = make([]int64, len(rice))
		reader.Rice(numbers, 14)
		assert.Equal(t, rice, numbers)

		numbers = make([]int64, 1)
		reader.Rice(numbers, 0)
		assert.Equal(t, []int64{-130}, numbers)

		reader.Rice(numbers, 30)
		assert.Equal(t, []int64{1<<31 - 1}, numbers)

		assert.Equal(t, 3, reader.Unsigned(2))
		require.NoError(t, reader.Err(), "chunks of %d bytes", chunk)

		reader.Align()
		assert.Equal(t, len(data.Bytes()), reader.Offset())
	}
}

// TestRice reads runs of codes of every parameter, whatever the size of the chunks.
//
// One number in 16 can be up to 60 times as large as the parameter suits, so codes that fit in a word
// and codes that do not follow each other in every order.
func TestRice(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 0))

	for parameter := range 31 {
		var data flactest.Bits

		want := make([]int64, 500)
		for at := range want {
			limit := int64(1) << parameter
			if random.IntN(16) == 0 {
				limit *= 60
			}

			limit = min(limit, 1<<31-1)

			want[at] = random.Int64N(2*limit+1) - limit
			data.Rice(want[at], parameter)
		}

		for _, chunk := range []int{1, 7, 64, 1 << 20} {
			reader := newReader(data.Bytes(), chunk)
			numbers := make([]int64, len(want))

			reader.Rice(numbers, parameter)
			require.NoError(t, reader.Err())
			require.Equal(t, want, numbers, "parameter %d, chunks of %d bytes", parameter, chunk)

			reader.Align()
			require.Equal(t, len(data.Bytes()), reader.Offset())
		}
	}
}

// TestConsumed checks that the bytes read so far come from the longest window, and that a byte counts once all of its
// bits are read.
func TestConsumed(t *testing.T) {
	t.Parallel()

	data := []byte{1, 2, 3, 4, 5}

	reader := new(Reader)
	reader.Reset(data[:2], 1, &flactest.Source{Data: data, Size: 3})
	assert.Equal(t, data[:1], reader.Consumed())

	reader.Unsigned(15)
	assert.Equal(t, data[:2], reader.Consumed())

	reader.Unsigned(17)
	require.NoError(t, reader.Err())
	assert.Equal(t, data, reader.Consumed())
}

// TestAlign checks that a reader on a byte boundary stays there, and that any other bit moves to the
// next one.
func TestAlign(t *testing.T) {
	t.Parallel()

	reader := new(Reader)
	reader.Reset(make([]byte, 8), 3, nil)

	reader.Align()
	assert.Equal(t, 3, reader.Offset())

	for width := 1; width <= 8; width++ {
		reader.Reset(make([]byte, 8), 3, nil)
		reader.Unsigned(width)
		reader.Align()
		assert.Equal(t, 4, reader.Offset(), "after %d bits", width)
	}
}

// TestShort checks that each read past the end gives the source's error, and that every read after it
// gives zeros.
func TestShort(t *testing.T) {
	t.Parallel()

	// read asks for more bits than data holds.
	tests := []struct {
		name string
		data []byte
		read func(reader *Reader)
	}{
		{"unsigned", []byte{0xff}, func(reader *Reader) { reader.Unsigned(9) }},
		{"signed", []byte{0xff, 0xff}, func(reader *Reader) { reader.Signed(make([]int64, 3), 6) }},
		{"unary", make([]byte, 100), func(reader *Reader) { assert.Zero(t, reader.Unary()) }},
		{"zeros of a Rice code", make([]byte, 100), func(reader *Reader) { reader.Rice(make([]int64, 1), 0) }},
		{"end of a Rice code", []byte{0x01}, func(reader *Reader) { reader.Rice(make([]int64, 1), 4) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reader := newReader(tt.data, 1)

			tt.read(reader)
			require.ErrorIs(t, reader.Err(), io.EOF)

			numbers := []int64{1, 2}

			reader.Signed(numbers[:1], 5)
			reader.Rice(numbers[1:], 5)
			assert.Equal(t, []int64{0, 0}, numbers)
			assert.Zero(t, reader.Unsigned(8))
			assert.Zero(t, reader.Unary())
			require.ErrorIs(t, reader.Err(), io.EOF)
		})
	}
}

// TestOverflow checks that a number of 33 bits is an error, both when its code fits in one word and
// when it does not.
func TestOverflow(t *testing.T) {
	t.Parallel()

	for _, parameter := range []int{12, 30} {
		var data flactest.Bits

		data.Rice(1<<31, parameter)
		data.Unsigned(math.MaxInt32, 31)

		reader := newReader(data.Bytes(), 16)

		reader.Rice(make([]int64, 1), parameter)
		require.ErrorIs(t, reader.Err(), ErrOverflow, "parameter %d", parameter)
		assert.Zero(t, reader.Unsigned(31))
	}
}
