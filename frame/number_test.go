// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestParseNumber checks the lowest and the highest number of each size, and that every cut of a
// coded number is short.
func TestParseNumber(t *testing.T) {
	t.Parallel()

	// numbers holds the lowest and the highest number that take up size bytes.
	tests := []struct {
		size    int
		numbers []uint64
	}{
		{1, []uint64{0, 0x7f}},
		{2, []uint64{0x80, 0x7ff}},
		{3, []uint64{0x800, 0xffff}},
		{4, []uint64{0x10000, 0x1fffff}},
		{5, []uint64{0x200000, 0x3ffffff}},
		{6, []uint64{0x4000000, 0x7fffffff}},
		{7, []uint64{0x80000000, 0xfffffffff}},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d bytes", tt.size), func(t *testing.T) {
			t.Parallel()

			for _, want := range tt.numbers {
				data := flactest.CodedNumber(want)

				number, size, err := parseNumber(append(data, 0xff))
				require.NoError(t, err, "%#x", want)
				assert.Equal(t, int64(want), number)
				assert.Equal(t, tt.size, size)

				for cut := 1; cut < len(data); cut++ {
					_, _, err := parseNumber(data[:cut])
					assert.ErrorIs(t, err, ErrShortHeader, "%#x cut to %d bytes", want, cut)
				}
			}
		})
	}
}

// TestParseNumberOverlong checks that a number coded in more bytes than it needs is taken.
func TestParseNumberOverlong(t *testing.T) {
	t.Parallel()

	number, size, err := parseNumber([]byte{0xe0, 0x80, 0x85})

	require.NoError(t, err)
	assert.Equal(t, int64(5), number)
	assert.Equal(t, 3, size)
}

// TestParseNumberInvalid covers first bytes that start no number, and later bytes that do not
// continue one, with and without the rest of the number.
func TestParseNumberInvalid(t *testing.T) {
	t.Parallel()

	for _, data := range [][]byte{
		{0x80},
		{0xbf, 0x80},
		{0xff, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80},
		{0xc2, 0x00},
		{0xc2, 0xc0},
		{0xe1, 0x80, 0x7f},
		{0xe1, 0x00},
		{0xfe, 0x80, 0xff},
	} {
		_, _, err := parseNumber(data)
		assert.ErrorIs(t, err, ErrNoHeader, "% x", data)
	}
}
