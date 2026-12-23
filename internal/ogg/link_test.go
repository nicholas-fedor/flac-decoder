// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLinkOver checks which page belongs to the FLAC stream of a later link without a first page. The link has a FLAC
// stream with the number 1, another stream with 2, and one with 3 whose first page is missing.
func TestLinkOver(t *testing.T) {
	t.Parallel()

	const frame = "\xff\xf8"

	for name, tt := range map[string]struct {
		next   page
		proven bool
		want   bool
	}{
		"unknown stream":              {at(400, 9, 0, frame), true, true},
		"stream without a first page": {at(400, 3, 0, frame), true, true},
		"stream of something else":    {at(400, 9, 0, "other"), true, false},
		"another stream of the link":  {at(400, 2, 0, frame), true, false},
		"FLAC stream of the link":     {at(400, 1, 0, frame), true, false},
		"damaged page":                {damaged(at(400, 9, 0, frame)), true, false},
		"number from a damaged page":  {at(400, 9, 0, frame), false, false},
	} {
		met := link{
			streams: map[uint32]bool{1: true, 2: true, 3: false}, start: 0, body: 200, end: 400, reach: 400, closed: 0,
			serial: 1, found: true, proven: tt.proven,
		}

		assert.Equal(t, tt.want, met.over(tt.next), name)
	}
}

// TestLinkExtend checks where the FLAC stream of a link ends. Only an intact page shows it, and an earlier page that the
// reader meets again after a move does not change it.
func TestLinkExtend(t *testing.T) {
	t.Parallel()

	met := new(link)

	for _, tt := range []struct {
		next   page
		closed int64
	}{
		{damaged(at(0, 1, flagLast, "")), 0}, {at(100, 1, 0, ""), 0}, {at(200, 1, flagLast, ""), 300}, {at(100, 1, 0, ""), 300},
	} {
		met.extend(tt.next)
		assert.Equal(t, tt.closed, met.closed, "page at %d", tt.next.start())
		assert.Equal(t, tt.closed > 0, met.past(at(300, 9, 0, "")))
		assert.False(t, met.past(at(299, 9, 0, "")))
	}
}
