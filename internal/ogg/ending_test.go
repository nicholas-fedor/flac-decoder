// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestEnding checks which later link ends a FLAC stream with the number 1. The first link also holds a video with
// the number 2. A link repeats it when its FLAC stream has the same number, whatever else it holds.
func TestEnding(t *testing.T) {
	t.Parallel()

	video, song := at(300, 2, flagFirst, "other"), at(400, 1, flagFirst, first)

	// pages holds the pages after the first link.
	for name, tt := range map[string]struct {
		pages []page
		// given is the number of pages after which the stream ends. A reader that comes again can know that sooner.
		given int
	}{
		"the same streams":        {[]page{video, song, at(500, 1, 0, audio)}, 3},
		"the FLAC stream alone":   {[]page{song, at(500, 2, 0, "more"), at(600, 1, 0, audio)}, 3},
		"a new video":             {[]page{at(300, 9, flagFirst, "other"), song, at(500, 9, 0, "more")}, 3},
		"the first page damaged":  {[]page{video, damaged(song), at(500, 1, 0, audio)}, 3},
		"the first page lost":     {[]page{video, at(500, 2, 0, "more"), at(600, 1, 0, audio)}, 3},
		"the video alone between": {[]page{video, at(400, 2, 0, "more"), at(500, 1, flagFirst, first)}, 3},
		"a damaged page before it": {
			[]page{video, damaged(at(400, 7, 0, "more")), at(500, 1, 0, audio)}, 3,
		},
		"another FLAC stream":            {[]page{at(300, 9, flagFirst, first)}, 0},
		"the video, another FLAC stream": {[]page{video, at(400, 9, flagFirst, first)}, 1},
		"the number of the video":        {[]page{at(300, 2, flagFirst, first)}, 0},
		"another FLAC stream beside it":  {[]page{song, at(500, 9, flagFirst, first), at(600, 1, 0, audio)}, 3},
		"a new video alone":              {[]page{at(300, 9, flagFirst, "other"), at(400, 9, 0, "more")}, 1},
		"a new video without more pages": {[]page{at(300, 9, flagFirst, "other"), at(400, 2, flagFirst, "other"), at(500, 2, 0, "more")}, 3},
		"the end comes again": {
			[]page{song, at(500, 1, flagLast, audio), at(600, 1, 0, audio)}, 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
			assert.False(t, takes(t, met, at(100, 2, flagFirst, "other")))
			assert.True(t, takes(t, met, at(200, 1, 0, audio)))

			confine(met, 0)

			for round := range 2 {
				for index, next := range tt.pages {
					ours, err := met.meet(next)
					assert.Equal(t, index < tt.given && (next.serial == 1 || !next.intact), ours, "page %d", index)

					if round == 0 || tt.given == len(tt.pages) {
						assert.Equal(t, index >= tt.given, err != nil, "page %d", index)
					}
				}

				met.move(0)
			}
		})
	}
}

// TestEndingEarlier checks a stream that ends with the second of two links that repeat each other. The end of the
// stream in the first one does not count then, so a third link can repeat them too. A later link with a video alone
// does not, although their FLAC stream has the number 0.
func TestEndingEarlier(t *testing.T) {
	t.Parallel()

	met := new(links)
	pages := []page{at(0, 0, flagFirst, first), at(100, 0, flagLast, audio), at(200, 0, flagFirst, first), at(300, 0, 0, audio)}

	for range 2 {
		for _, next := range pages {
			assert.True(t, takes(t, met, next))
		}

		confine(met, 200)
		met.move(0)
	}

	met.move(300)
	assert.True(t, takes(t, met, at(400, 0, 0, audio)))
	assert.True(t, takes(t, met, at(500, 0, flagFirst, first)))
	assert.True(t, takes(t, met, at(600, 0, 0, audio)))
	assert.False(t, takes(t, met, at(700, 2, flagFirst, "other")))

	_, err := met.meet(at(800, 2, 0, "more"))
	assert.Equal(t, io.EOF, err)
}

// TestEndingMoves moves past the end of the FLAC stream, to a later link whose FLAC stream has the same number. The
// stream has still ended, whatever has shown it.
func TestEndingMoves(t *testing.T) {
	t.Parallel()

	again := at(600, 1, flagFirst, first)

	// between holds the pages after the first link, which end the stream.
	for name, between := range map[string][]page{
		"another FLAC stream":   {at(300, 3, flagFirst, first), at(400, 3, 0, audio)},
		"a new video":           {at(300, 9, flagFirst, "other"), at(400, 9, 0, "more")},
		"the end of the stream": {at(300, 1, flagFirst, first), at(400, 1, 0, audio), at(500, 1, flagLast, audio)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for _, next := range []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, "other"), at(200, 1, 0, audio)} {
				takes(t, met, next)
			}

			confine(met, 0)

			var ended error

			for _, next := range append(between, again) {
				if ended == nil {
					_, ended = met.meet(next)
				}
			}

			assert.Equal(t, io.EOF, ended)

			met.move(200)
			assert.True(t, takes(t, met, at(200, 1, 0, audio)))
			met.move(700)

			_, ended = met.meet(at(700, 1, 0, audio))
			assert.Equal(t, io.EOF, ended)
		})
	}
}

// TestEndingStart checks later links that repeat the first one, in which the first page of the FLAC stream is
// damaged. A move that leads to the first page of a new video shows nothing of the page before it.
func TestEndingStart(t *testing.T) {
	t.Parallel()

	song, video, fresh := at(300, 1, flagFirst, first), at(300, 2, flagFirst, "other"), at(400, 9, flagFirst, "other")

	// pages holds the pages after the first link, and last is a page of the FLAC stream after them. moved reports
	// whether the reader has met the later pages before and moved back.
	for name, tt := range map[string]struct {
		pages []page
		last  page
		moved bool
	}{
		"the first page lost again": {[]page{video}, at(400, 1, 0, "tags"), false},
		"a move to a new video":     {[]page{song, fresh, at(500, 9, 0, "more")}, at(600, 1, 0, audio), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for _, next := range []page{at(0, 2, flagFirst, "other"), damaged(at(100, 1, flagFirst, first)), at(200, 1, 0, audio)} {
				takes(t, met, next)
			}

			confine(met, 0)

			if tt.moved {
				met.move(410)
				takes(t, met, fresh)
				takes(t, met, tt.pages[2])
				met.move(210)
			}

			for _, next := range tt.pages {
				takes(t, met, next)
			}

			assert.True(t, takes(t, met, tt.last))
		})
	}
}

// TestEndingDamaged checks that a wrong number in the damaged first page of a FLAC stream does not end it. An
// intact page then shows whether the link repeats the last one.
func TestEndingDamaged(t *testing.T) {
	t.Parallel()

	for serial, want := range map[uint32]error{1: nil, 3: io.EOF} {
		met := new(links)

		assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
		assert.True(t, takes(t, met, at(100, 1, 0, audio)))

		confine(met, 0)

		assert.False(t, takes(t, met, at(200, 9, flagFirst, "other")))
		assert.True(t, takes(t, met, damaged(at(300, 5, flagFirst, first))))
		assert.False(t, takes(t, met, at(400, 9, 0, "more")))

		_, err := met.meet(at(500, serial, 0, audio))
		assert.Equal(t, want, err)
	}
}

// TestEndingPassed checks that a later link shows no lack of a FLAC stream before the reader has gone through its
// first pages. A move can pass over some of them. A frame outside the pages comes after all of them.
func TestEndingPassed(t *testing.T) {
	t.Parallel()

	video, more := at(200, 9, flagFirst, "other"), at(400, 9, 0, "more")

	met := new(links)
	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	assert.True(t, takes(t, met, at(100, 1, 0, audio)))
	confine(met, 0)

	assert.False(t, takes(t, met, video))
	met.move(400)
	assert.False(t, takes(t, met, more))
	met.move(100)
	assert.True(t, takes(t, met, at(100, 1, 0, audio)))
	assert.False(t, takes(t, met, video))

	framed := junk(300, 400)
	framed.framed = true

	assert.True(t, takes(t, met, framed))

	_, err := met.meet(more)
	assert.Equal(t, io.EOF, err)
}

// TestEndingOrder checks that a link ends the FLAC stream although the reader has been in a later one first. Its
// pages then seem to be in the first link, along with the last page of the stream and a page of another one.
func TestEndingOrder(t *testing.T) {
	t.Parallel()

	met, song := new(links), at(0, 1, flagFirst, first)

	assert.True(t, takes(t, met, song))
	confine(met, 0)
	met.move(600)
	assert.True(t, takes(t, met, at(600, 1, 0, audio)))
	assert.False(t, takes(t, met, at(700, 9, 0, "more")))
	assert.True(t, takes(t, met, at(800, 1, flagLast, audio)))

	met.move(500)
	assert.True(t, takes(t, met, at(500, 1, flagFirst, first)))

	met.move(0)
	assert.True(t, takes(t, met, song))
	assert.False(t, takes(t, met, at(200, 9, flagFirst, "other")))

	_, err := met.meet(at(300, 9, 0, "more"))
	assert.Equal(t, io.EOF, err)

	met.move(0)
	assert.True(t, takes(t, met, song))
	met.move(600)

	_, err = met.meet(at(600, 1, 0, audio))
	assert.Equal(t, io.EOF, err)
}

// TestEndingInside checks a later link with a second FLAC stream. A move leads to the audio of that one, which seems
// to start a link of its own. A reader that comes from the start of the link then still goes on through all of it.
func TestEndingInside(t *testing.T) {
	t.Parallel()

	met := new(links)

	assert.True(t, takes(t, met, at(0, 1, flagFirst, first)))
	confine(met, 0)
	met.move(500)

	_, err := met.meet(at(500, 3, 0, audio))
	assert.Equal(t, io.EOF, err)

	met.move(0)

	for _, next := range []page{
		at(0, 1, flagFirst, first), at(100, 1, 0, audio), at(200, 1, flagFirst, first), at(300, 3, flagFirst, first),
		at(400, 1, 0, audio), at(500, 3, 0, audio), at(600, 1, 0, audio),
	} {
		assert.Equal(t, next.serial == 1, takes(t, met, next), "page at %d", next.start())
	}
}

// TestEndingRemember checks when a search shows that nothing more of the FLAC stream comes. The stream ends at 500.
func TestEndingRemember(t *testing.T) {
	t.Parallel()

	settled, open := &link{proven: true}, new(link)

	// The search goes from start to next within a link, or to the end of the file when next is empty. want reports
	// whether it shows that nothing more comes.
	for name, tt := range map[string]struct {
		last   *link
		within *link
		start  int64
		next   page
		want   bool
	}{
		"end of the file":            {settled, settled, 300, page{}, true},
		"page after the end":         {settled, settled, 300, at(500, 2, 0, "other"), true},
		"page that only seems to be": {settled, settled, 300, at(400, 2, 0, "other"), false},
		"search after the end":       {settled, settled, 500, at(600, 2, 0, "other"), false},
		"no last link":               {nil, settled, 300, page{}, false},
		"no link":                    {settled, nil, 300, page{}, false},
		"unknown FLAC stream":        {settled, open, 300, page{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := ending{last: tt.last, bound: 500}

			met.remember(tt.start, tt.within, tt.next)
			assert.Equal(t, tt.want, met.empty(tt.start, tt.within))
			assert.False(t, met.empty(tt.start-1, tt.within))
			assert.False(t, met.empty(tt.start, open))
		})
	}
}

// TestEndingBarren checks that a reader goes over a long video after the audio only once, wherever it moves to later.
// The file ends after the video, or another FLAC stream follows. That one plays once the reader is confined to it, or
// to no link.
func TestEndingBarren(t *testing.T) {
	t.Parallel()

	for _, next := range []string{"", audio} {
		made := new(madeFile)

		made.other(otherSerial, flagFirst, "other")
		made.add(flacSerial, flagFirst, first, mappingSize)
		made.add(flacSerial, 0, audio, 0)

		end := int64(len(made.data))

		for range 10 {
			made.other(otherSerial, 0, strings.Repeat("o", maxSegments*maxSegments))
		}

		if next != "" {
			made.add(secondSerial, flagFirst, first, mappingSize)
			made.add(secondSerial, 0, next, 0)
		}

		file := bytes.NewReader(made.data)
		reader := startReader(file)

		collect(t, made.data, reader.Metadata)
		reader.Confine(made.given[0])

		// The first search starts in the video. The second one shows that nothing comes before that either.
		known := int64(len(made.data))

		for _, offset := range []int64{made.starts[7], end, 0, made.starts[2], made.starts[5], made.starts[12]} {
			move(t, reader, file, offset)

			want := made.from(offset)
			want = want[:len(want)-len(made.from(end))]

			assert.True(t, slices.Equal(want, collect(t, made.data, reader.all)), "offset %d", offset)
			assert.Less(t, file.Size()-int64(file.Len()), max(offset, known)+2*ReadSize, "offset %d", offset)

			known = max(min(known, offset), end)
		}

		for _, change := range []func(){func() { reader.Confine(int64(len(made.data)) - 1) }, reader.Release} {
			change()
			move(t, reader, file, end)
			assert.True(t, slices.Equal(made.from(end), collect(t, made.data, reader.all)))
		}
	}
}
