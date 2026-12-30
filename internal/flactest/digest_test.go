// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"crypto/md5"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDigest checks the MD5 and the number of samples of two reads, whether the second one ends the
// audio or fails.
func TestDigest(t *testing.T) {
	t.Parallel()

	for end, want := range map[error]error{io.EOF: nil, ErrBroken: ErrBroken} {
		reads := 0

		sum, groups, err := Digest(func(dst []int32) (int, error) {
			reads++
			if reads == 1 {
				return copy(dst, []int32{1, -1, 2, -2}), nil
			}

			return copy(dst, []int32{3, -3}), end
		}, 2, 16)

		require.ErrorIs(t, err, want)
		assert.Equal(t, md5.Sum([]byte{1, 0, 0xff, 0xff, 2, 0, 0xfe, 0xff, 3, 0, 0xfd, 0xff}), sum)
		assert.Equal(t, int64(3), groups)
	}
}

// TestAppendPCM checks the bytes of a sample at the bit depths where their number changes.
func TestAppendPCM(t *testing.T) {
	t.Parallel()

	// want holds the bytes of the sample, without the 7 that is there before them.
	tests := []struct {
		want     []byte
		sample   int32
		bitDepth int
	}{
		{[]byte{0xfe}, -2, 4},
		{[]byte{0xfe}, -2, 8},
		{[]byte{0x23, 0x01}, 0x123, 9},
		{[]byte{0xfe, 0xff}, -2, 16},
		{[]byte{0x45, 0x23, 0x01}, 0x12345, 20},
		{[]byte{0x00, 0x00, 0x00, 0x80}, -1 << 31, 32},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d in %d bits", tt.sample, tt.bitDepth), func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, append([]byte{7}, tt.want...), appendPCM([]byte{7}, []int32{tt.sample}, tt.bitDepth))
		})
	}
}
