// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// TestParseVorbisComment covers repeated names, values with an equals sign, empty names and values,
// bytes that are not UTF-8 and fields without an equals sign.
func TestParseVorbisComment(t *testing.T) {
	t.Parallel()

	comment, err := ParseVorbisComment(flactest.VorbisComment{
		Vendor: "encoder 1.0",
		Fields: []string{"ARTIST=One", "no equals sign", "", "artist=Two", "X=a=b", "EMPTY=", "=nameless", "T\xcdTULO=caf\xe9"},
	}.Bytes())

	require.NoError(t, err)
	assert.Equal(t, VorbisComment{
		Vendor: "encoder 1.0",
		Fields: []Field{
			{"ARTIST", "One"}, {"artist", "Two"}, {"X", "a=b"}, {"EMPTY", ""}, {"", "nameless"}, {"T\xcdTULO", "caf\xe9"},
		},
	}, comment)
}

// TestParseVorbisCommentDamaged covers counts and sizes that do not fit the block. The fields before
// the damage are kept.
func TestParseVorbisCommentDamaged(t *testing.T) {
	t.Parallel()

	whole := flactest.VorbisComment{Vendor: "v", Fields: []string{"A=1", "B=2"}}.Bytes()
	countTooHigh := slices.Clone(whole)
	countTooHigh[5] = 200
	countTooLow := slices.Clone(whole)
	countTooLow[5] = 1
	sizeTooHigh := slices.Clone(whole)
	sizeTooHigh[19] = 0xff

	// fields holds the fields that are kept.
	tests := []struct {
		name   string
		body   []byte
		fields []Field
	}{
		{"count too high", countTooHigh, []Field{{"A", "1"}, {"B", "2"}}},
		{"count too low", countTooLow, []Field{{"A", "1"}}},
		{"size too high", sizeTooHigh, []Field{{"A", "1"}}},
		{"ends inside a field", whole[:len(whole)-1], []Field{{"A", "1"}}},
		{"ends inside a size", whole[:len(whole)-4], []Field{{"A", "1"}}},
		{"ends inside the count", whole[:7], nil},
		{"ends after the vendor", whole[:5], nil},
		{"bytes after the last field", append(slices.Clone(whole), 1, 2, 3, 4, 5), []Field{{"A", "1"}, {"B", "2"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			comment, err := ParseVorbisComment(tt.body)

			require.NoError(t, err)
			assert.Equal(t, VorbisComment{Vendor: "v", Fields: tt.fields}, comment)
		})
	}
}

// TestParseVorbisCommentMalformed covers a body that ends before the vendor does.
func TestParseVorbisCommentMalformed(t *testing.T) {
	t.Parallel()

	for _, body := range [][]byte{nil, {1, 0, 0}, {1, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff, 'v'}} {
		comment, err := ParseVorbisComment(body)

		require.ErrorIs(t, err, ErrMalformed)
		assert.Zero(t, comment)
	}
}

// TestParseVorbisCommentLimit checks that the fields past the first 100,000 are left out.
func TestParseVorbisCommentLimit(t *testing.T) {
	t.Parallel()

	body := slices.Concat(
		[]byte{0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}, slices.Repeat([]byte{2, 0, 0, 0, 'A', '='}, 100_001),
	)

	comment, err := ParseVorbisComment(body)

	require.NoError(t, err)
	assert.Len(t, comment.Fields, 100_000)
}

// TestVorbisCommentLookup covers names in another case, repeated names and names that are not there.
func TestVorbisCommentLookup(t *testing.T) {
	t.Parallel()

	comment := VorbisComment{Fields: []Field{{"Artist", "One"}, {"TITLE", ""}, {"ARTIST", "Two"}}}

	assert.Equal(t, "One", comment.Get("artist"))
	assert.Equal(t, []string{"One", "Two"}, comment.Values("ARTIST"))
	assert.Empty(t, comment.Get("title"))
	assert.Equal(t, []string{""}, comment.Values("title"))
	assert.Empty(t, comment.Get("ALBUM"))
	assert.Nil(t, comment.Values("ALBUM"))
}

// TestVorbisCommentLookupBytes checks that only the letters A to Z match in another case. Names with
// different bytes that are not UTF-8 are different names, and so are letters that Unicode folds to
// ASCII ones.
func TestVorbisCommentLookupBytes(t *testing.T) {
	t.Parallel()

	comment := VorbisComment{Fields: []Field{{"GR\xdcSSE", "ü"}, {"GR\xd6SSE", "ö"}, {"TRAC\u212a", "sign"}, {"[TRACK]", "7"}}}

	assert.Equal(t, "ö", comment.Get("gr\xd6sse"))
	assert.Equal(t, []string{"ü"}, comment.Values("GR\xdcSSE"))
	assert.Empty(t, comment.Get("TRACK"))
	assert.Equal(t, "7", comment.Get("[track]"))
	assert.Empty(t, comment.Get("{track}"))
}
