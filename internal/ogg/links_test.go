// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLinksDamage checks which stream a link takes as its FLAC stream when a damaged page shows one first.
func TestLinksDamage(t *testing.T) {
	t.Parallel()

	start := damaged(at(0, 9, flagFirst, first))
	found := new(links)

	assert.True(t, takes(t, found, start))
	assert.True(t, takes(t, found, at(100, 1, 0, "\xff\xf8")))
	assert.False(t, takes(t, found, at(200, 9, 0, "more")), "an intact page has shown another number")

	proven := new(links)

	assert.True(t, takes(t, proven, start))
	assert.True(t, takes(t, proven, at(100, 9, 0, "tags")))
	assert.Zero(t, proven.current.start)
	assert.True(t, takes(t, proven, at(200, 1, 0, "\xff\xf8")))
	assert.Equal(t, int64(200), proven.current.start, "an intact page has shown the same number")
}

// TestLinksDamagedStart checks that a damaged page does not start another link, whatever its flags say.
func TestLinksDamagedStart(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.True(t, takes(t, met, at(100, 1, 0, "\xff\xf8")))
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
		assert.True(t, takes(t, met, at(1000*start+200, serial, 0, "\xff\xf8")))
		assert.True(t, takes(t, met, damaged(at(1000*start+300, serial, 0, "more"))))
		assert.False(t, takes(t, met, damaged(at(1000*start+400, serial+1, 0, "other"))))
	}
}

// TestLinksEnded checks which pages show after a move that the last link has ended, and which show that the reader is
// still in it. Without a last link, the stream goes on.
func TestLinksEnded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		next page
		err  error
		// reach is how far the link is then known to go.
		reach int64
	}{
		{"page of the FLAC stream", at(500, 1, 0, "more"), nil, 600},
		{"page of the other stream", at(500, 2, 0, "more"), nil, 600},
		{"page of another link", at(500, 9, 0, "\xff\xf8"), io.EOF, 300},
		{"first page of another link", at(500, 9, flagFirst, first), io.EOF, 300},
		{"damaged page", damaged(at(500, 9, 0, "more")), nil, 300},
		{"damaged page of the FLAC stream", damaged(at(500, 1, 0, "more")), nil, 600},
		{"page after the last known one", at(300, 9, 0, "more"), nil, 400},
		{"damaged page of the other stream", damaged(at(500, 2, 0, "more")), nil, 300},
	}

	for _, tt := range tests {
		met := new(links)

		assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
		assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
		assert.True(t, takes(t, met, at(200, 1, 0, "\xff\xf8")))

		met.last = met.at(200)
		met.move(500)

		_, err := met.meet(tt.next)
		assert.Equal(t, tt.err, err, tt.name)
		assert.Equal(t, tt.reach, met.last.reach, tt.name)

		met.last = nil

		met.move(500)
		takes(t, met, tt.next)
	}
}

// TestLinksClosed checks that nothing after the last page of the FLAC stream belongs to it, once it has a last link.
// Without one, bytes outside the pages still do.
func TestLinksClosed(t *testing.T) {
	t.Parallel()

	met := new(links)
	other := junk(300, 400)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
	assert.True(t, takes(t, met, at(200, 1, flagLast, "\xff\xf8")))
	assert.True(t, takes(t, met, other))

	met.last = met.at(0)

	for _, next := range []page{other, at(300, 2, 0, "other"), at(300, 1, 0, "\xff\xf8"), at(300, 9, flagFirst, first)} {
		_, err := met.meet(next)
		assert.Equal(t, io.EOF, err)
	}

	assert.True(t, takes(t, met, at(200, 1, flagLast, "\xff\xf8")))
}

// TestLinksPass checks bytes outside the pages. A link goes on after those that follow it. After those that come after
// a move, a page of an unknown stream still ends it.
func TestLinksPass(t *testing.T) {
	t.Parallel()

	for offset, want := range map[int64]error{200: nil, 500: io.EOF} {
		met := new(links)

		met.pass(junk(offset, offset+100))
		assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
		assert.True(t, takes(t, met, at(100, 1, 0, "\xff\xf8")))

		met.last = met.at(0)
		met.move(offset)
		met.pass(junk(offset, offset+100))

		_, err := met.meet(at(offset+100, 9, 0, "unknown"))
		assert.Equal(t, want, err)

		// What the reader has met stays known when it goes back.
		reach := met.last.reach

		met.pass(junk(100, 150))
		takes(t, met, at(100, 1, 0, "\xff\xf8"))
		assert.Equal(t, reach, met.last.reach)
	}
}

// TestLinksShown checks a link whose only page is damaged and shows no FLAC stream. A page after a move can then still
// show it.
func TestLinksShown(t *testing.T) {
	t.Parallel()

	met := new(links)

	takes(t, met, damaged(at(0, 1, 0, "lost")))
	met.move(500)
	assert.True(t, takes(t, met, at(500, 1, 0, "\xff\xf8")))
}

// TestLinksMovedBack checks that the first pages of a link start no other one after a move to its start.
func TestLinksMovedBack(t *testing.T) {
	t.Parallel()

	met := new(links)

	for range 2 {
		assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
		assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
		assert.True(t, takes(t, met, at(200, 1, 0, "tags")))
		assert.Zero(t, met.current.start)
		met.move(50)
	}
}

// TestLinksJoined checks a link whose first pages are missing. After a move, a page of a stream that it has not shown
// yet does not end it, but the start of the next link does.
func TestLinksJoined(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, 0, "\xff\xf8")))

	met.last = met.at(0)
	assert.False(t, takes(t, met, at(100, 4, 0, "another")))

	met.move(200)
	assert.False(t, takes(t, met, at(250, 2, 0, "other")))

	_, err := met.meet(at(350, 3, flagFirst, first))
	require.Equal(t, io.EOF, err)
	assert.Equal(t, int64(350), met.current.start)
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

	met.last = met.at(300)
	assert.False(t, takes(t, met, at(400, 3, 0, "another")))

	met.move(500)
	assert.True(t, takes(t, met, at(500, 1, 0, "\xff\xf8")))
	assert.False(t, takes(t, met, at(600, 3, 0, "another")))

	met.move(900)
	assert.False(t, takes(t, met, at(900, 3, 0, "another")))
	takes(t, met, damaged(at(1000, 4, 0, "another")))
	assert.NotContains(t, met.current.streams, uint32(4), "a damaged page can have a wrong number")
}

// TestLinksUnproven checks a link whose FLAC stream only damaged pages have shown. A page with another number after a
// move is not taken for that stream, unless it follows the pages that the reader has met.
func TestLinksUnproven(t *testing.T) {
	t.Parallel()

	for _, confined := range []bool{false, true} {
		met := new(links)

		assert.True(t, takes(t, met, damaged(at(0, 1, flagFirst, first))))
		assert.True(t, takes(t, met, damaged(at(100, 1, 0, "\xff\xf8"))))

		if confined {
			met.last = met.at(0)
		}

		met.move(500)

		ours, err := met.meet(at(500, 9, 0, "\xff\xf8"))
		assert.False(t, ours)
		assert.Equal(t, confined, err != nil)

		met.move(150)
		assert.True(t, takes(t, met, at(200, 2, 0, "\xff\xf8")), "the number in the damaged pages was wrong")
		assert.True(t, met.current.proven)
	}
}

// TestLinksRenamed checks that a page stays in its link after a move, although a page further on has changed the number
// of the FLAC stream to that of an earlier page. All of them are damaged.
func TestLinksRenamed(t *testing.T) {
	t.Parallel()

	met := new(links)
	pages := []page{
		damaged(at(0, 1, flagLast, "other")), damaged(at(100, 9, flagFirst, "\xff\xf8")), damaged(at(200, 1, 0, "\xff\xf8")),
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
	assert.True(t, takes(t, met, at(200, 1, 0, "\xff\xf8")))
	assert.False(t, takes(t, met, at(300, 9, 0, "tags")))
	assert.Zero(t, met.current.start)

	for range 2 {
		assert.True(t, takes(t, met, at(400, 9, 0, "\xff\xf8")))
		assert.Equal(t, int64(400), met.current.start)
		assert.False(t, takes(t, met, at(500, 1, 0, "more")))
		met.move(400)
	}
}

// TestLinksSamePages checks that the reader takes the same pages when it goes back, although later pages have shown
// which stream they belong to. The first page of that stream is missing.
func TestLinksSamePages(t *testing.T) {
	t.Parallel()

	const frame = "\xff\xf8"

	// The later stream shows after the damaged page that it has no audio. The only one shows late that it has some.
	later := []page{at(0, 1, flagFirst, first), damaged(at(100, 9, 0, frame)), at(200, 9, 0, "more")}
	only := []page{at(0, 2, flagFirst, "other"), at(100, 9, 0, "more"), at(200, 9, 0, frame)}

	for _, tt := range []struct {
		pages []page
		want  []bool
	}{{later, []bool{true, true, false}}, {only, []bool{false, true, true}}} {
		met := new(links)

		for range 2 {
			for at, next := range tt.pages {
				assert.Equal(t, tt.want[at], takes(t, met, next), "page %d", at)
			}

			met.move(0)
		}
	}
}

// TestLinksTwoTracks checks a link with two FLAC streams. The first one plays, and the other one starts no link.
func TestLinksTwoTracks(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.False(t, takes(t, met, at(100, 2, flagFirst, first)))
	assert.True(t, takes(t, met, at(200, 1, 0, "\xff\xf8")))
	assert.False(t, takes(t, met, at(300, 2, 0, "\xff\xf8")))
	assert.Zero(t, met.current.start)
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

// TestLinksOrder checks that links stay in the order of the file when they are met in another one, and that a link
// met again is the same one.
func TestLinksOrder(t *testing.T) {
	t.Parallel()

	met := new(links)

	for _, start := range []int64{100, 2000, 1000, 2000, 100} {
		met.open(start)
		assert.True(t, takes(t, met, at(start, uint32(start), flagFirst, first)))
	}

	starts := make([]int64, 0, len(met.met))
	for _, next := range met.met {
		starts = append(starts, next.start)
	}

	assert.Equal(t, []int64{100, 1000, 2000}, starts)
	assert.Equal(t, 3, met.count)
	assert.Nil(t, met.at(99))

	for offset, want := range map[int64]int64{100: 100, 999: 100, 1000: 1000, 1999: 1000, 2000: 2000, 9000: 2000} {
		assert.Equal(t, want, met.at(offset).start, "offset %d", offset)
	}
}

// TestLinksLimit checks that a file with an endless number of streams or links does not take up more and more
// memory.
func TestLinksLimit(t *testing.T) {
	t.Parallel()

	streams, chain := new(links), new(links)

	for index := range int64(maxMet + 100) {
		assert.False(t, takes(t, streams, at(index*100, uint32(index), flagFirst, "other")))
		assert.True(t, takes(t, chain, at(index*200, uint32(index), flagFirst, first)))
		assert.True(t, takes(t, chain, at(index*200+100, uint32(index), 0, "\xff\xf8")))
	}

	assert.Len(t, streams.current.streams, maxMet)
	assert.Len(t, streams.met, 1)
	assert.Len(t, chain.met, maxMet)
	assert.Equal(t, maxMet, chain.count)
	assert.Empty(t, chain.current.streams)
}
