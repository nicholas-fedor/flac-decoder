// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestSelectTypes covers no types, some types and types without content.
func TestSelectTypes(t *testing.T) {
	t.Parallel()

	every := selectTypes(nil)

	assert.Len(t, every, len(contentTypes))
	assert.NotContains(t, slices.Collect(maps.Values(every)), false)

	some := selectTypes([]Type{TypePicture, TypePadding, 100})

	assert.True(t, some[TypePicture])
	assert.False(t, some[TypeVorbisComment])
	assert.False(t, some[TypePadding])
	assert.False(t, some[100])
}

// TestAdd adds a malformed block of each type that can be malformed, then a good one of each type.
// Another block counts except after a good one of a type that a stream can hold only once.
func TestAdd(t *testing.T) {
	t.Parallel()

	var blocks Blocks

	malformed := []Type{TypeStreamInfo, TypeApplication, TypeVorbisComment, TypeCueSheet, TypePicture}
	for _, kind := range malformed {
		assert.True(t, blocks.add(kind, nil), "type %d", kind)
	}

	assert.Equal(t, Blocks{Malformed: malformed}, blocks)

	assert.False(t, blocks.add(TypeStreamInfo, flactest.StreamInfo{Channels: 1}.Bytes()))
	assert.True(t, blocks.add(TypeApplication, []byte("test")))
	assert.False(t, blocks.add(TypeSeekTable, flactest.SeekPoint{BlockSize: 1}.Bytes()))
	assert.False(t, blocks.add(TypeVorbisComment, flactest.VorbisComment{Fields: []string{"A=1"}}.Bytes()))
	assert.True(t, blocks.add(TypeCueSheet, disc.Bytes()))
	assert.True(t, blocks.add(TypePicture, flactest.Picture{Type: 3}.Bytes()))
	assert.True(t, blocks.add(TypePadding, nil))

	assert.Equal(t, 2, blocks.StreamInfo.Channels)
	assert.Len(t, blocks.Applications, 1)
	assert.Len(t, blocks.SeekTable, 1)
	assert.Equal(t, "1", blocks.VorbisComment.Get("A"))
	assert.Len(t, blocks.CueSheets, 1)
	assert.Len(t, blocks.Pictures, 1)
	assert.Equal(t, malformed, blocks.Malformed)
}
