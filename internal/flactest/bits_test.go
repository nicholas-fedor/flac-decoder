// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestBits checks the bits of each kind of number, spelled out in the comments.
func TestBits(t *testing.T) {
	t.Parallel()

	// want holds the bytes that write leads to.
	tests := []struct {
		name  string
		write func(out *Bits)
		want  []byte
	}{
		{"nothing", func(*Bits) {}, nil},
		{"unsigned across a byte", func(out *Bits) { out.Unsigned(1, 3); out.Unsigned(0x1ff, 9) }, []byte{0x3f, 0xf0}},
		{"only the low bits", func(out *Bits) { out.Unsigned(0xfa5, 8) }, []byte{0xa5}},
		{"signed", func(out *Bits) { out.Signed(-2, 4); out.Signed(5, 4) }, []byte{0xe5}},
		{"unary", func(out *Bits) { out.Unary(0); out.Unary(9) }, []byte{0x80, 0x20}},
		// 3 folds to 6, which is 1 and 10. -3 folds to 5, which is 1 and 01.
		{"rice", func(out *Bits) { out.Rice(3, 2); out.Rice(-3, 2) }, []byte{0b01100101}},
		// 0 folds to 0 and -1 folds to 1.
		{"rice without a low part", func(out *Bits) { out.Rice(0, 0); out.Rice(-1, 0) }, []byte{0b10100000}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out Bits

			tt.write(&out)

			assert.Equal(t, tt.want, out.Bytes())
		})
	}
}
