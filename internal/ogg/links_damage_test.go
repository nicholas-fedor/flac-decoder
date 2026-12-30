// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLinksDamage checks which stream a link takes as its FLAC stream when a damaged page shows one first.
func TestLinksDamage(t *testing.T) {
	t.Parallel()

	start := damaged(at(0, 9, flagFirst, first))
	found := new(links)

	assert.True(t, takes(t, found, start))
	assert.True(t, takes(t, found, at(100, 1, 0, audio)))
	assert.False(t, takes(t, found, at(200, 9, 0, "more")), "an intact page has shown another number")

	proven := new(links)

	assert.True(t, takes(t, proven, start))
	assert.True(t, takes(t, proven, at(100, 9, 0, "tags")))
	assert.Zero(t, proven.current.start)
	assert.True(t, takes(t, proven, at(200, 1, 0, audio)))
	assert.Equal(t, int64(200), proven.current.start, "an intact page has shown the same number")
}

// TestLinksDamagedStart checks that a damaged page does not start another link, whatever its flags say.
func TestLinksDamagedStart(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.True(t, takes(t, met, at(100, 1, 0, audio)))
	assert.True(t, takes(t, met, damaged(at(200, 1, flagFirst, "more"))))
	assert.Zero(t, met.current.start)
	assert.True(t, takes(t, met, at(300, 1, 0, "more")))
}

// TestLinksOther checks that a damaged page of another stream is left out in every link.
func TestLinksOther(t *testing.T) {
	t.Parallel()

	met := new(links)

	for start := range int64(3) {
		serial := uint32(10 * start)

		assert.True(t, takes(t, met, at(1000*start, serial, flagFirst, first)))
		assert.False(t, takes(t, met, at(1000*start+100, serial+1, flagFirst, "other")))
		assert.True(t, takes(t, met, at(1000*start+200, serial, 0, audio)))
		assert.True(t, takes(t, met, damaged(at(1000*start+300, serial, 0, "more"))))
		assert.False(t, takes(t, met, damaged(at(1000*start+400, serial+1, 0, "other"))))
	}
}

// TestLinksUnproven checks a link whose FLAC stream only damaged pages have shown. A page with another number after a
// move is not taken for that stream, unless it follows the pages that the reader has met.
func TestLinksUnproven(t *testing.T) {
	t.Parallel()

	for _, confined := range []bool{false, true} {
		met := new(links)

		assert.True(t, takes(t, met, damaged(at(0, 1, flagFirst, first))))
		assert.True(t, takes(t, met, damaged(at(100, 1, 0, audio))))

		if confined {
			confine(met, 0)
		}

		met.move(500)

		ours, err := met.meet(at(500, 9, 0, audio))
		assert.False(t, ours)
		assert.Equal(t, confined, err != nil)

		met.move(150)
		assert.True(t, takes(t, met, at(200, 2, 0, audio)), "the number in the damaged pages was wrong")
		assert.True(t, met.current.proven)
	}
}

// TestLinksRenamed checks that a page stays in its link after a move, although a page further on has changed the number
// of the FLAC stream to that of an earlier page. All of them are damaged.
func TestLinksRenamed(t *testing.T) {
	t.Parallel()

	met := new(links)
	pages := []page{
		damaged(at(0, 1, flagLast, "other")), damaged(at(100, 9, flagFirst, audio)), damaged(at(200, 1, 0, audio)),
	}

	for range 2 {
		for _, next := range pages {
			assert.True(t, takes(t, met, next))
			assert.Zero(t, met.current.start)
		}

		met.move(0)
	}
}

// TestLinksLostStart checks two links with the first page of the second one missing. The first page of it that holds
// audio starts it, also when an earlier one of the same stream does not.
func TestLinksLostStart(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
	assert.True(t, takes(t, met, at(200, 1, 0, audio)))
	assert.False(t, takes(t, met, at(300, 9, 0, "tags")))
	assert.Zero(t, met.current.start)

	for range 2 {
		assert.True(t, takes(t, met, at(400, 9, 0, audio)))
		assert.Equal(t, int64(400), met.current.start)
		assert.False(t, takes(t, met, at(500, 1, 0, "more")))
		met.move(400)
	}
}

// TestLinksOpening checks a damaged page among the first ones of a link. The link goes on after it when the page is
// marked as a first one too.
func TestLinksOpening(t *testing.T) {
	t.Parallel()

	for flags, start := range map[byte]int64{flagFirst: 0, 0: 200} {
		met := new(links)

		assert.False(t, takes(t, met, at(0, 2, flagFirst, "other")))
		takes(t, met, damaged(at(100, 3, flags, "another")))
		assert.True(t, takes(t, met, at(200, 1, flagFirst, first)))
		assert.Equal(t, start, met.current.start)
	}
}

// TestLinksShown checks a link whose only page is damaged and shows no FLAC stream. A page after a move can then still
// show it.
func TestLinksShown(t *testing.T) {
	t.Parallel()

	met := new(links)

	takes(t, met, damaged(at(0, 1, 0, "lost")))
	met.move(500)
	assert.True(t, takes(t, met, at(500, 1, 0, audio)))
}

// TestLinksUnknown checks a link with a damaged first page, whose number the link does not hold. A page with that
// number does not end the link while the reader is in it. The link holds the number from then on, so such a page does
// not end it after a move either. Those of its FLAC stream never do.
func TestLinksUnknown(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.False(t, takes(t, met, at(0, 2, flagFirst, "other")))
	assert.True(t, takes(t, met, damaged(at(100, 1, flagFirst, first))))
	assert.True(t, takes(t, met, damaged(at(200, 3, flagFirst, "another"))))
	assert.True(t, takes(t, met, at(300, 1, 0, "tags")))

	confine(met, 300)
	assert.False(t, takes(t, met, at(400, 3, 0, "another")))

	met.move(500)
	assert.True(t, takes(t, met, at(500, 1, 0, audio)))
	assert.False(t, takes(t, met, at(600, 3, 0, "another")))

	met.move(900)
	assert.False(t, takes(t, met, at(900, 3, 0, "another")))
	takes(t, met, damaged(at(1000, 4, 0, "another")))
	assert.NotContains(t, met.current.streams, uint32(4), "a damaged page can have a wrong number")
}
