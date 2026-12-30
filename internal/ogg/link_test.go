// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLinkOver checks which page belongs to the FLAC stream of a later link without a first page. The link has a FLAC
// stream with the number 1, another stream with 2, and one with 3 whose first page is missing.
func TestLinkOver(t *testing.T) {
	t.Parallel()

	// next is a page after the link, and proven reports whether an intact page has shown the number of its FLAC stream.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			met := link{
				streams: map[uint32]bool{1: true, 2: true, 3: false}, start: 0, body: 200, end: 400, reach: 400, closed: 0,
				serial: 1, found: true, proven: tt.proven,
			}

			assert.Equal(t, tt.want, met.over(tt.next))
		})
	}
}

// TestLinkExtend checks where the FLAC stream of a link ends. An earlier page that the reader meets again after a
// move does not change it.
func TestLinkExtend(t *testing.T) {
	t.Parallel()

	met := new(link)

	// The pages come in this order. closed is where the stream ends after each one, or 0 when nothing shows it.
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

// TestLinkClosedAgain checks that a later link with the same number does not count after the last page of the FLAC
// stream. The reader has been in that link before, and has met the last page before or after it is confined.
func TestLinkClosedAgain(t *testing.T) {
	t.Parallel()

	song, end := at(0, 1, flagFirst, first), at(100, 1, flagLast, audio)
	again, more := at(200, 1, flagFirst, first), at(300, 1, 0, audio)

	met := new(links)
	assert.True(t, takes(t, met, song))
	confine(met, 0)
	met.move(200)
	assert.True(t, takes(t, met, again))
	met.move(0)
	assert.True(t, takes(t, met, song))
	assert.True(t, takes(t, met, end))

	for _, next := range []page{more, junk(300, 400)} {
		met.move(300)

		_, err := met.meet(next)
		assert.Equal(t, io.EOF, err)
	}

	made := new(madeFile)

	for range 2 {
		made.add(flacSerial, flagFirst, first, mappingSize)
		made.add(flacSerial, flagLast, audio, 0)
	}

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	assert.Equal(t, made.given, collect(t, made.data, reader.all))
	reader.Confine(made.given[0])
	move(t, reader, file, made.starts[3])
	assert.Empty(t, collect(t, made.data, reader.all))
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

// TestLinkAgainJoins checks that bytes are not in the pages of the same link when the first page has come again between
// them. A reader that has been in the later ones first finds that too.
func TestLinkAgainJoins(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	for range 2 {
		made.add(flacSerial, flagFirst, first, mappingSize)
		made.add(flacSerial, 0, "\xff\xf8one", 0)
	}

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)

	for _, offset := range []int64{made.starts[3], 0} {
		move(t, reader, file, offset)

		_, err := reader.all()
		require.NoError(t, err)
	}

	collect(t, made.data, reader.all)
	assert.True(t, reader.Joins(made.starts[0], made.starts[1]))
	assert.False(t, reader.Joins(made.starts[1], made.starts[3]))
	assert.True(t, reader.Joins(made.starts[2], made.starts[3]))
}

// TestLinkDamagedEnd checks that a move to a damaged page at the end of a link goes on into the next one.
func TestLinkDamagedEnd(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, "\xff\xf8one", 0)
	made.add(flacSerial, 0, "\xff\xf8two", 0)

	last := made.starts[2]
	made.data[last+checksumAt] ^= 1

	made.add(secondSerial, flagFirst, first, mappingSize)
	made.add(secondSerial, 0, "\xff\xf8three", 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)
	move(t, reader, file, last+1)
	assert.Equal(t, made.from(last), collect(t, made.data, reader.all))
}

// TestLinkDoubts moves to a page of a stream that the reader has not met, so the FLAC stream seems to have ended. A
// reader that comes there from the start finds that the link repeats the stream.
func TestLinkDoubts(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, audio, 0)
	made.add(flacSerial, flagFirst, first, mappingSize)
	made.other(otherSerial, flagFirst, "other")
	made.other(otherSerial, 0, "more")
	made.add(flacSerial, 0, audio, 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)
	reader.Confine(made.given[0])
	collect(t, made.data, func() (Part, error) { return reader.Next(made.starts[3]) })
	move(t, reader, file, made.starts[4])
	assert.Empty(t, collect(t, made.data, reader.all))

	move(t, reader, file, 0)
	assert.Equal(t, made.given, collect(t, made.data, reader.all))
}

// TestLinkInside moves into the first pages of a link that repeats the FLAC stream. The next page starts another FLAC
// stream of that link, so the first one seems to have ended. A reader that comes there from the start finds the rest.
func TestLinkInside(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, audio, 0)
	made.add(flacSerial, flagFirst, first, mappingSize)
	made.other(secondSerial, flagFirst, first)
	made.add(flacSerial, 0, audio, 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)
	reader.Confine(made.given[0])
	move(t, reader, file, made.starts[3]+1)
	assert.Empty(t, collect(t, made.data, reader.all))

	move(t, reader, file, 0)
	assert.Equal(t, made.given, collect(t, made.data, reader.all))
}

// TestLinkNumbers moves to a page whose number is that of a video in the first link. It is in a later link, where the
// first page of its stream is lost. A reader that comes from the start gives it, since it can hold the FLAC stream.
func TestLinkNumbers(t *testing.T) {
	t.Parallel()

	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.other(secondSerial, flagFirst, "other")
	made.add(flacSerial, 0, audio, 0)
	made.other(thirdSerial, flagFirst, "other")
	made.add(secondSerial, 0, "more", 0)

	file := bytes.NewReader(made.data)
	reader := startReader(file)

	collect(t, made.data, reader.Metadata)
	reader.Confine(made.given[0])
	move(t, reader, file, made.starts[4])
	assert.Empty(t, collect(t, made.data, reader.all))

	move(t, reader, file, 0)
	assert.Equal(t, made.given, collect(t, made.data, reader.all))
}

// TestLinkSameNumbers checks files that follow each other and number their streams in the same way, although the numbers
// stand for other streams. The FLAC stream of each one plays, and the first one ends before the second one.
func TestLinkSameNumbers(t *testing.T) {
	t.Parallel()

	type stream struct {
		serial uint32
		body   string
	}

	video, song := stream{1, "other"}, stream{2, first}

	// next holds the streams of the second file.
	for name, next := range map[string][]stream{
		"FLAC stream first":               {{1, first}},
		"FLAC stream first, then a video": {{1, first}, {2, "other"}},
		"another FLAC stream":             {{1, "other"}, {3, first}},
		"two videos":                      {{1, "other"}, {2, "other"}, {3, first}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			made, own := new(madeFile), 0

			for index, group := range [][]stream{{video, song}, next, {video, song}} {
				for _, flags := range []byte{flagFirst, 0} {
					for _, each := range group {
						switch {
						case each.body != first:
							made.other(each.serial, flags, "other")
						case flags == flagFirst:
							made.add(each.serial, flags, first, mappingSize)
						default:
							made.add(each.serial, flags, audio, 0)
						}
					}
				}

				if index == 0 {
					own = len(made.given)
				}
			}

			made.check(t)

			file := bytes.NewReader(made.data)
			reader := startReader(file)

			collect(t, made.data, reader.Metadata)
			reader.Confine(made.given[0])
			move(t, reader, file, 0)
			assert.Equal(t, made.given[:own], collect(t, made.data, reader.all))
		})
	}
}
