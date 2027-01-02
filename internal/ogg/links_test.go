// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLinksEnded checks which pages show after a move that the last link has ended, and which show that the reader is
// still in it. Without a last link, the stream goes on.
func TestLinksEnded(t *testing.T) {
	t.Parallel()

	// next is the first page after the move, and err shows whether the stream has ended there.
	tests := []struct {
		name string
		next page
		err  error
		// reach is how far the link is then known to go.
		reach int64
	}{
		{"page of the FLAC stream", at(500, 1, 0, "more"), nil, 600},
		{"page of the other stream", at(500, 2, 0, "more"), nil, 600},
		{"page of another link", at(500, 9, 0, audio), io.EOF, 300},
		{"first page of another link", at(500, 9, flagFirst, first), io.EOF, 300},
		{"damaged page", damaged(at(500, 9, 0, "more")), nil, 300},
		{"damaged page of the FLAC stream", damaged(at(500, 1, 0, "more")), nil, 600},
		{"page after the last known one", at(300, 9, 0, "more"), nil, 400},
		{"damaged page of the other stream", damaged(at(500, 2, 0, "more")), nil, 300},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
			assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
			assert.True(t, takes(t, met, at(200, 1, 0, audio)))

			confine(met, 200)
			met.move(500)

			_, err := met.meet(tt.next)
			assert.Equal(t, tt.err, err)
			assert.Equal(t, tt.reach, met.ending.last.reach)

			met.ending.last = nil

			met.move(500)
			takes(t, met, tt.next)
		})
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
	assert.True(t, takes(t, met, at(200, 1, flagLast, audio)))
	assert.True(t, takes(t, met, other))

	confine(met, 0)

	for _, next := range []page{other, at(300, 2, 0, "other"), at(300, 1, 0, audio), at(300, 9, flagFirst, first)} {
		_, err := met.meet(next)
		assert.Equal(t, io.EOF, err)
	}

	assert.True(t, takes(t, met, at(200, 1, flagLast, audio)))
}

// TestLinksPass checks bytes outside the pages. A link goes on after those that follow it. After those that come after
// a move, a page of an unknown stream still ends it.
func TestLinksPass(t *testing.T) {
	t.Parallel()

	for offset, want := range map[int64]error{200: nil, 500: io.EOF} {
		met := new(links)

		met.pass(junk(offset, offset+100))
		assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
		assert.True(t, takes(t, met, at(100, 1, 0, audio)))

		confine(met, 0)
		met.move(offset)
		met.pass(junk(offset, offset+100))

		_, err := met.meet(at(offset+100, 9, 0, "unknown"))
		assert.Equal(t, want, err)

		// What the reader has met stays known when it goes back.
		reach := met.ending.last.reach

		met.pass(junk(100, 150))
		takes(t, met, at(100, 1, 0, audio))
		assert.Equal(t, reach, met.ending.last.reach)
	}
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

	assert.True(t, takes(t, met, at(0, 1, 0, audio)))

	confine(met, 0)
	assert.False(t, takes(t, met, at(100, 4, 0, "another")))

	met.move(200)
	assert.False(t, takes(t, met, at(250, 2, 0, "other")))

	_, err := met.meet(at(350, 3, flagFirst, first))
	require.Equal(t, io.EOF, err)
	assert.Equal(t, int64(350), met.current.start)
}

// TestLinksSamePages checks that the reader takes the same pages when it goes back, although later pages have shown
// which stream they belong to. The first page of that stream is missing.
func TestLinksSamePages(t *testing.T) {
	t.Parallel()

	// want reports for each page whether it belongs to the stream.
	for name, tt := range map[string]struct {
		pages []page
		want  []bool
	}{
		"no audio after a damaged page": {
			[]page{at(0, 1, flagFirst, first), damaged(at(100, 9, 0, audio)), at(200, 9, 0, "more")}, []bool{true, true, false},
		},
		"late audio": {
			[]page{at(0, 2, flagFirst, "other"), at(100, 9, 0, "more"), at(200, 9, 0, audio)}, []bool{false, true, true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for range 2 {
				for at, next := range tt.pages {
					assert.Equal(t, tt.want[at], takes(t, met, next), "page %d", at)
				}

				met.move(0)
			}
		})
	}
}

// TestLinksTwoTracks checks a link with two FLAC streams. The first one plays, and the other one starts no link.
func TestLinksTwoTracks(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.False(t, takes(t, met, at(100, 2, flagFirst, first)))
	assert.True(t, takes(t, met, at(200, 1, 0, audio)))
	assert.False(t, takes(t, met, at(300, 2, 0, audio)))
	assert.Zero(t, met.current.start)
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
		assert.True(t, takes(t, chain, at(index*200+100, uint32(index), 0, audio)))
	}

	assert.Len(t, streams.current.streams, maxMet)
	assert.Len(t, streams.met, 1)
	assert.Len(t, chain.met, maxMet)
	assert.Equal(t, maxMet, chain.count)
	assert.Empty(t, chain.current.streams)
}
