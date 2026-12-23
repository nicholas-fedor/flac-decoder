// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestVorbisCommentBytes checks the little-endian sizes and the order of the strings.
func TestVorbisCommentBytes(t *testing.T) {
	t.Parallel()

	comment := VorbisComment{Vendor: "me", Fields: []string{"A=1", "B="}}

	assert.Equal(t, "\x02\x00\x00\x00me\x02\x00\x00\x00\x03\x00\x00\x00A=1\x02\x00\x00\x00B=", string(comment.Bytes()))
}

// TestPictureBytes checks the big-endian sizes and the order of the fields.
func TestPictureBytes(t *testing.T) {
	t.Parallel()

	picture := Picture{
		Type: 3, MediaType: "i/p", Description: "d", Width: 4, Height: 5, Depth: 6, Colors: 7, Data: []byte{8, 9},
	}

	want := "\x00\x00\x00\x03\x00\x00\x00\x03i/p\x00\x00\x00\x01d" +
		"\x00\x00\x00\x04\x00\x00\x00\x05\x00\x00\x00\x06\x00\x00\x00\x07\x00\x00\x00\x02\x08\x09"

	assert.Equal(t, want, string(picture.Bytes()))
}
