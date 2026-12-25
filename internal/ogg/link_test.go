// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLinkOver checks which page belongs to the FLAC stream of a later link without a first page. The link has a FLAC
// stream with the number 1, another stream with 2, and one with 3 whose first page is missing.
func TestLinkOver(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		next   page
		proven bool
		want   bool
	}{
		"unknown stream":              {at(400, 9, 0, audio), true, true},
		"stream without a first page": {at(400, 3, 0, audio), true, true},
		"stream of something else":    {at(400, 9, 0, "other"), true, false},
		"another stream of the link":  {at(400, 2, 0, audio), true, false},
		"FLAC stream of the link":     {at(400, 1, 0, audio), true, false},
		"damaged page":                {damaged(at(400, 9, 0, audio)), true, false},
		"number from a damaged page":  {at(400, 9, 0, audio), false, false},
	} {
		met := link{
			streams: map[uint32]bool{1: true, 2: true, 3: false}, start: 0, body: 200, end: 400, reach: 400, closed: 0,
			serial: 1, found: true, proven: tt.proven,
		}

		assert.Equal(t, tt.want, met.over(tt.next), name)
	}
}

// TestLinkExtend checks where the FLAC stream of a link ends. An earlier page that the reader meets again after a
// move does not change it.
func TestLinkExtend(t *testing.T) {
	t.Parallel()

	met := new(link)

	for _, tt := range []struct {
		next   page
		closed int64
	}{
		{at(100, 1, 0, ""), 0}, {at(200, 1, flagLast, ""), 300}, {at(100, 1, 0, ""), 300},
	} {
		met.extend(tt.next)
		assert.Equal(t, tt.closed, met.closed, "page at %d", tt.next.start())
		assert.Equal(t, tt.closed > 0, met.past(300))
		assert.False(t, met.past(299))
	}
}

// TestLinkClosedJoins checks that pages after the last one of a FLAC stream do not belong to it, although they have its
// number and the reader has met them first.
func TestLinkClosedJoins(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, "\xff\xf8one", 0)
	made.add(flacSerial, flagLast, "\xff\xf8two", 0)
	made.add(flacSerial, 0, "\xff\xf8later", 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)

	move(t, reader, file, made.starts[3])
	collect(t, made.data, reader.all)
	assert.True(t, reader.Joins(made.starts[1], made.starts[3]))

	move(t, reader, file, made.starts[1])
	collect(t, made.data, reader.all)
	assert.True(t, reader.Joins(made.starts[1], made.starts[2]))
	assert.False(t, reader.Joins(made.starts[1], made.starts[3]))
}
