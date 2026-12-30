// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestAudio checks the bits of each type of subframe, spelled out field by field.
func TestAudio(t *testing.T) {
	t.Parallel()

	rice := func(parameter int) Partition { return Partition{Parameter: parameter, Escaped: Unescaped} }

	// Each case has a subframe and the bits that Audio gives for it.
	tests := []struct {
		name     string
		subframe Subframe
		// want holds the fields in binary.
		want []string
	}{
		{
			name:     "constant",
			subframe: Subframe{Type: Constant, BitDepth: 8, Samples: []int64{-2, -2, -2}},
			want:     []string{"0", "000000", "0", "11111110"},
		},
		{
			name:     "verbatim",
			subframe: Subframe{Type: Verbatim, BitDepth: 4, Samples: []int64{1, -1}},
			want:     []string{"0", "000001", "0", "0001", "1111"},
		},
		{
			name:     "wasted bits",
			subframe: Subframe{Type: Verbatim, BitDepth: 6, Wasted: 3, Samples: []int64{8, -16}},
			want:     []string{"0", "000001", "1", "001", "001", "110"},
		},
		{
			name: "fixed of order 2",
			subframe: Subframe{
				// The differences are 2, 4, 2, then 2, -2.
				Type: Fixed + 2, BitDepth: 8, Samples: []int64{1, 3, 7, 9}, Partitions: []Partition{rice(1)},
			},
			want: []string{
				"0", "001010", "0", "00000001", "00000011",
				// Coding method, partition order and parameter, then 4 and 3 as Rice codes.
				"00", "0000", "0001", "0010", "011",
			},
		},
		{
			name: "linear of order 1",
			subframe: Subframe{
				// The predictions are 3*4>>1 and 3*7>>1.
				Type: Linear + 1, BitDepth: 8, Samples: []int64{4, 7, 9}, Precision: 3, Shift: 1,
				Coefficients: []int64{3}, Partitions: []Partition{{Parameter: 0, Escaped: 2}},
			},
			want: []string{
				"0", "100000", "0", "00000100", "0010", "00001", "011",
				"00", "0000", "1111", "00010", "01", "11",
			},
		},
		{
			name: "partitions with wide parameters",
			subframe: Subframe{
				Type: Fixed + 1, BitDepth: 8, Samples: []int64{5, 6, 6, 6},
				Partitions: []Partition{rice(16), {Parameter: 0, Escaped: 0}},
			},
			want: []string{
				"0", "001001", "0", "00000101",
				"01", "0001", "10000", "1", "0000000000000010", "11111", "00000",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var want Bits

			for _, field := range tt.want {
				for _, bit := range field {
					want.Unsigned(uint64(bit-'0'), 1)
				}
			}

			assert.Equal(t, want.Bytes(), Audio(tt.subframe))
		})
	}
}
