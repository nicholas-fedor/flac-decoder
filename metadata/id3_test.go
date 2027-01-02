// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestID3Rest covers tags with and without a footer, the largest size and invalid headers.
func TestID3Rest(t *testing.T) {
	t.Parallel()

	// want is the number of bytes after the header of the tag, and ok reports whether that header is valid.
	tests := []struct {
		name string
		head []byte
		want int64
		ok   bool
	}{
		{"no footer", flactest.ID3v2{Body: 257}.Bytes(), 257, true},
		{"footer", flactest.ID3v2{Body: 257, Footer: true}.Bytes(), 267, true},
		{"empty", flactest.ID3v2{}.Bytes(), 0, true},
		{"largest", []byte("ID3\x03\x00\x00\x7f\x7f\x7f\x7f"), 1<<28 - 1, true},
		{"invalid version", []byte("ID3\xff\x00\x00\x00\x00\x00\x01"), 0, false},
		{"invalid revision", []byte("ID3\x04\xff\x00\x00\x00\x00\x01"), 0, false},
		{"invalid size", []byte("ID3\x04\x00\x00\x00\x00\x80\x01"), 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rest, ok := id3Rest(tt.head)

			assert.Equal(t, tt.want, rest)
			assert.Equal(t, tt.ok, ok)
		})
	}
}
