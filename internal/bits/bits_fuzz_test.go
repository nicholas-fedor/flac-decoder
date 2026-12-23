// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package bits

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// plain reads numbers one bit at a time.
type plain struct {
	// data holds the bytes of the frame.
	data []byte
	// at is the number of bits read.
	at int
	// short reports whether a read went past the end.
	short bool
}

// bit reads one bit, or 0 past the end.
func (p *plain) bit() uint64 {
	if p.at >= len(p.data)*8 {
		p.short = true

		return 0
	}

	bit := p.data[p.at/8] >> (7 - p.at%8) & 1
	p.at++

	return uint64(bit)
}

// unsigned reads an unsigned number.
func (p *plain) unsigned(width int) uint64 {
	var number uint64
	for range width {
		number = number<<1 | p.bit()
	}

	return number
}

// signed reads a two's complement number.
func (p *plain) signed(width int) int64 {
	number := int64(p.unsigned(width))
	if number >= 1<<(width-1) {
		number -= 1 << width
	}

	return number
}

// unary counts zeros up to a one.
func (p *plain) unary() int {
	zeros := 0
	for p.bit() == 0 && !p.short {
		zeros++
	}

	return zeros
}

// rice reads a Rice code.
func (p *plain) rice(parameter int) int64 {
	folded := uint64(p.unary())<<parameter | p.unsigned(parameter)
	if folded%2 == 1 {
		return -int64(folded/2) - 1
	}

	return int64(folded / 2)
}

// FuzzReader checks every read against one that takes a bit at a time, while the window grows.
//
// Each byte of reads picks a kind of number and its width. The seed corpus holds reads of every
// kind, and Rice codes with long runs of zeros.
func FuzzReader(f *testing.F) {
	var codes flactest.Bits

	codes.Rice(3000, 2)
	codes.Rice(-1, 7)
	codes.Rice(1<<31-1, 30)

	f.Add([]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0}, []byte{0x05, 0x31, 0x40, 0x83, 0xc0}, uint8(3))
	f.Add(codes.Bytes(), []byte{0x82, 0x87, 0x9e}, uint8(1))
	f.Add(make([]byte, 64), []byte{0x40, 0x80}, uint8(200))

	f.Fuzz(func(t *testing.T, data, reads []byte, chunk uint8) {
		reader := newReader(data, int(chunk)+1)
		want := &plain{data: data, at: 0, short: false}

		for _, read := range reads {
			numbers := make([]int64, 3)
			expected := make([]int64, 3)
			width := int(read & 0x1f)

			switch read >> 6 {
			case 0:
				numbers[0], expected[0] = int64(reader.Unsigned(width)), int64(want.unsigned(width))
			case 1:
				numbers[0], expected[0] = int64(reader.Unary()), int64(want.unary())
			case 2:
				reader.Rice(numbers, min(width, 30))

				for at := range expected {
					expected[at] = want.rice(min(width, 30))
				}
			default:
				reader.Signed(numbers, width+1)

				for at := range expected {
					expected[at] = want.signed(width + 1)
				}
			}

			if want.short {
				require.ErrorIs(t, reader.Err(), io.EOF)

				return
			}

			require.Equal(t, expected, numbers)

			if reader.Err() != nil {
				require.ErrorIs(t, reader.Err(), ErrOverflow)
				assert.Greater(t, max(numbers[0], -numbers[0], numbers[1], -numbers[1], numbers[2], -numbers[2]), int64(1<<31-1))

				return
			}

			require.Equal(t, want.at/8, reader.Offset())
		}
	})
}
