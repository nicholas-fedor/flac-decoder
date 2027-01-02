// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLinksBrokenOff checks which of two FLAC streams a reader takes when the second one comes to its audio. That is
// the first one when it has gone on after its first page. A reader that goes back has to give the same answer.
func TestLinksBrokenOff(t *testing.T) {
	t.Parallel()

	song, more := at(0, 1, flagFirst, first), at(0, 1, 0, "tags")
	next, tags := at(0, 2, flagFirst, first), at(0, 2, 0, "tags")
	video, whole := at(0, 9, flagFirst, "other"), at(0, 1, flagFirst|flagLast, first)

	// Each case has the pages before the audio of the second stream. They follow each other without a gap.
	for name, tt := range map[string]struct {
		before []page
		serial uint32
	}{
		"first pages only":                     {[]page{song, next, tags}, 2},
		"with a video":                         {[]page{song, video, next, tags}, 2},
		"with a damaged page":                  {[]page{song, damaged(video), next, tags}, 2},
		"with other bytes":                     {[]page{song, junk(0, 100), next, tags}, 2},
		"an only page":                         {[]page{whole, next, tags}, 2},
		"an only page and a video":             {[]page{whole, video, next, tags}, 2},
		"a later page":                         {[]page{song, next, tags, more}, 1},
		"a damaged later page":                 {[]page{song, next, tags, damaged(more)}, 1},
		"a later page after a video":           {[]page{song, video, next, more}, 1},
		"a later page and other bytes":         {[]page{song, junk(0, 100), next, more}, 1},
		"other bytes that can be a later page": {[]page{song, next, junk(0, 100), tags}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pages := slices.Concat(tt.before, []page{at(0, 2, 0, audio), damaged(video), at(0, 2, 0, "more")})
			for index := range pages {
				pages[index].end = int64(100 * (index + 1))
			}

			met := new(links)

			for _, offset := range []int64{0, 0, 100, 200, 0} {
				met.move(offset)

				var ours bool
				for _, page := range pages[offset/100:] {
					ours = takes(t, met, page)
				}

				assert.Equal(t, tt.serial, met.current.serial, "from offset %d", offset)
				assert.Equal(t, tt.serial == 2, ours, "from offset %d", offset)
			}
		})
	}
}

// TestLinksBrokenOffDamaged checks a damaged page with the first audio of the second FLAC stream. A reader takes it on
// the way there and when it goes back.
func TestLinksBrokenOffDamaged(t *testing.T) {
	t.Parallel()

	met := new(links)

	for range 2 {
		met.move(0)

		takes(t, met, at(0, 1, flagFirst, first))
		takes(t, met, at(100, 2, flagFirst, first))

		assert.True(t, takes(t, met, damaged(at(200, 2, 0, audio))))
		assert.True(t, takes(t, met, at(300, 2, 0, audio)))
	}
}

// TestLinksBrokenOffMove checks a move from the first pages of two FLAC streams to the audio of the second one. It can
// pass over later pages of the first one, so that one still counts. Once the reader has met every page up to the audio,
// they decide.
func TestLinksBrokenOffMove(t *testing.T) {
	t.Parallel()

	start := []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, first)}
	sound := at(300, 2, 0, audio)

	// between is the page before the audio, and serial is the number of the stream that then plays.
	for name, tt := range map[string]struct {
		between page
		serial  uint32
	}{
		"a later page of the first":  {at(200, 1, 0, "tags"), 1},
		"a later page of the second": {at(200, 2, 0, "tags"), 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for _, page := range start {
				takes(t, met, page)
			}

			met.move(250)

			for _, page := range []page{at(250, 2, 0, "more"), sound, damaged(sound)} {
				assert.False(t, takes(t, met, page))
			}

			met.move(0)

			var ours bool
			for _, page := range slices.Concat(start, []page{tt.between, sound}) {
				ours = takes(t, met, page)
			}

			assert.Equal(t, tt.serial, met.current.serial)
			assert.Equal(t, tt.serial == 2, ours)
		})
	}
}

// TestLinksBrokenOffLater checks a move from the first pages of two FLAC streams into a later link, which has the number
// of the first one again. The page there does not show that the first one has gone on, so the second one still plays.
func TestLinksBrokenOffLater(t *testing.T) {
	t.Parallel()

	met := new(links)
	start := []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, first)}

	for _, page := range start {
		takes(t, met, page)
	}

	// The first page of the later link lies at 400, where the reader has not been.
	met.move(500)
	takes(t, met, at(500, 1, 0, "tags"))
	takes(t, met, junk(600, 700))

	met.move(0)

	for _, page := range append(start, at(200, 2, 0, "tags")) {
		takes(t, met, page)
	}

	assert.True(t, takes(t, met, at(300, 2, 0, audio)))
}

// TestLinksBrokenOffMarker checks a first FLAC stream that starts with the native marker. Its first page can hold all
// of its metadata, so audio of the other stream does not show that it has broken off.
func TestLinksBrokenOffMarker(t *testing.T) {
	t.Parallel()

	met := new(links)

	for range 2 {
		met.move(0)

		assert.True(t, takes(t, met, at(0, 1, flagFirst, marker)))
		assert.False(t, takes(t, met, at(100, 2, flagFirst, first)))
		assert.False(t, takes(t, met, at(200, 2, 0, audio)))
		assert.True(t, takes(t, met, at(300, 1, 0, audio)))
	}
}

// TestLinksBrokenOffEnd checks a move to the last page of the first FLAC stream, over the audio of the second one. When
// the reader goes back, the second one plays up to its own end, also when the stream is confined to the link.
func TestLinksBrokenOffEnd(t *testing.T) {
	t.Parallel()

	// confined reports whether the stream is confined to its link.
	for name, confined := range map[string]bool{"any link": false, "confined": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)
			start := []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, first)}

			for _, page := range start {
				takes(t, met, page)
			}

			if confined {
				met.ending.last = met.current
			}

			met.move(400)
			takes(t, met, at(400, 1, flagLast, audio))
			met.ending.remember(0, met.current, page{})

			met.move(0)

			for _, page := range start {
				takes(t, met, page)
			}

			for offset := int64(200); offset < 700; offset += 100 {
				if offset != 400 {
					assert.True(t, takes(t, met, at(offset, 2, 0, audio)), "at %d", offset)
				}
			}

			assert.Zero(t, met.current.closed)
			assert.Zero(t, met.ending.bound)
			assert.Nil(t, met.ending.within)

			takes(t, met, at(700, 2, flagLast, audio))
			assert.Equal(t, int64(800), met.current.closed)
		})
	}
}

// TestLinksBrokenOffRepeat checks a stream that is confined to a link whose first FLAC stream has broken off. A later
// link repeats the second one. The reader goes on into it, also when it has met that link before the second one has
// taken the place of the first.
func TestLinksBrokenOffRepeat(t *testing.T) {
	t.Parallel()

	start := []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, first)}
	later := []page{at(300, 2, flagFirst, first), at(400, 2, 0, audio)}

	// early reports whether the reader has met the later link before.
	for name, early := range map[string]bool{"in turn": false, "after an early look": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for _, page := range start {
				takes(t, met, page)
			}

			met.ending.last = met.current

			if early {
				met.move(300)

				_, err := met.meet(later[0])
				assert.Equal(t, io.EOF, err)

				met.ending.remember(0, met.at(0), later[0])
			}

			met.move(0)

			for _, page := range slices.Concat(start, []page{at(200, 2, 0, audio)}, later) {
				takes(t, met, page)
			}

			assert.True(t, takes(t, met, at(500, 2, 0, audio)))
		})
	}
}

// TestLinksBrokenOffTail checks that the last page of a FLAC stream that has broken off does not show whether the file
// is cut.
func TestLinksBrokenOffTail(t *testing.T) {
	t.Parallel()

	met := new(links)
	start := []page{at(0, 1, flagFirst, first), at(100, 2, flagFirst, first)}

	for _, page := range start {
		takes(t, met, page)
	}

	met.move(400)
	takes(t, met, at(400, 1, 0, audio))
	assert.True(t, met.unended())

	met.move(0)

	for _, page := range append(start, at(200, 2, 0, audio), at(300, 2, flagLast, audio)) {
		takes(t, met, page)
	}

	assert.False(t, met.unended())
}

// TestLinksBrokenOffTwice checks two FLAC streams that started with another one that has broken off. Only one of them
// plays, on the way there and when the reader goes back.
func TestLinksBrokenOffTwice(t *testing.T) {
	t.Parallel()

	broken, second, third := at(0, 1, flagFirst, first), at(100, 2, flagFirst, first), at(200, 3, flagFirst, first)

	// Each case has the pages before the audio, the stream whose audio comes first, and the one that plays.
	for name, tt := range map[string]struct {
		before []page
		sounds uint32
		plays  uint32
	}{
		"audio of the second one first": {[]page{broken, second, third}, 2, 2},
		// Bytes before the last first page cannot hide a later page.
		"other bytes between the first pages": {
			[]page{broken, second, junk(200, 300), at(300, 3, flagFirst, first)}, 2, 2,
		},
		// The first stream that has gone on plays, although its audio comes later.
		"audio of the third one first": {
			[]page{broken, second, third, at(300, 2, 0, "tags"), at(400, 3, 0, "tags")}, 3, 2,
		},
		"the first page of the second one again": {
			[]page{broken, second, third, at(300, 2, flagFirst, first), at(400, 2, 0, "tags"), at(500, 3, 0, "tags")}, 3, 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for range 2 {
				met.move(0)

				for _, page := range tt.before {
					takes(t, met, page)
				}

				start, serial := int64(100*len(tt.before)), tt.sounds
				for range 4 {
					assert.Equal(t, serial == tt.plays, takes(t, met, at(start, serial, 0, audio)))

					// The two streams have the numbers 2 and 3.
					start, serial = start+100, 5-serial
				}
			}
		})
	}
}

// TestLinksBeside checks the damaged first page of another FLAC stream. It does not belong to the stream that has started
// before it. It can be the start of the next stream once that one has ended or gone on.
func TestLinksBeside(t *testing.T) {
	t.Parallel()

	beside := damaged(at(200, 2, flagFirst, first))

	// before holds the pages before the damaged one, and want reports whether that one belongs to the stream.
	for name, tt := range map[string]struct {
		before []page
		want   bool
	}{
		"after the first page":        {[]page{at(100, 1, flagFirst, first)}, false},
		"after a damaged first page":  {[]page{damaged(at(100, 1, flagFirst, first))}, true},
		"after the end of the stream": {[]page{at(100, 1, flagFirst|flagLast, first)}, true},
		"after audio":                 {[]page{at(0, 1, flagFirst, first), at(100, 1, 0, audio)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := new(links)

			for _, page := range tt.before {
				takes(t, met, page)
			}

			assert.Equal(t, tt.want, takes(t, met, beside))
		})
	}
}
