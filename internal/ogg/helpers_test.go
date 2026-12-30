// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// Numbers of the streams in the tests.
const (
	// flacSerial is the number of the FLAC stream.
	flacSerial = 1
	// otherSerial is the number of a stream of something else.
	otherSerial = 2
	// secondSerial is the number of the FLAC stream of a second link.
	secondSerial = 3
	// thirdSerial is the number of the FLAC stream of a third link.
	thirdSerial = 4
)

// first is the body of the first page of a FLAC stream.
const first = mapping + "\x00\x00\x00" + marker + "info"

// audio is the body of a page that starts with a frame.
const audio = "\xff\xf8"

// header stands for a whole frame header. A frame search takes no other bytes for one, as a checksum would.
const header = "\xff\xf8header"

// madeFile is an Ogg file, along with which of its bytes belong to the FLAC stream.
type madeFile struct {
	// data holds the bytes of the file.
	data []byte
	// starts holds the offset of each page.
	starts []int64
	// given holds the offset of each byte of the FLAC stream.
	given []int64
}

// flakyReader fails before every read that gives bytes.
type flakyReader struct {
	io.Reader

	// failed reports whether the last read failed.
	failed bool
}

// Read fails, or reads.
func (f *flakyReader) Read(buffer []byte) (int, error) {
	f.failed = !f.failed
	if f.failed {
		return 0, flactest.ErrBroken
	}

	return f.Reader.Read(buffer)
}

// findHeader is a frame search that finds the header, or its start where nothing can complete it. Its
// first byte alone shows none.
func findHeader(data []byte, ended bool) (int, bool) {
	for at := range data {
		if rest := string(data[at:]); strings.HasPrefix(rest, header) || strings.HasPrefix(header, rest) {
			return at, len(rest) >= len(header) || ended && len(rest) > 1
		}
	}

	return len(data), false
}

// all reads the next part, however far away it is.
func (r *Reader) all() (Part, error) {
	return r.Next(math.MaxInt64)
}

// give adds bytes that belong to the FLAC stream.
func (m *madeFile) give(data string) {
	for at := range len(data) {
		m.given = append(m.given, int64(len(m.data)+at))
	}

	m.data = append(m.data, data...)
}

// add adds a page. The bytes of its body after the given number belong to the FLAC stream.
func (m *madeFile) add(serial uint32, flags byte, body string, skipped int) {
	whole := flactest.OggPacket(serial, flags, body)
	given := len(body) - skipped

	m.starts = append(m.starts, int64(len(m.data)))
	m.data = append(m.data, whole[:len(whole)-given]...)

	m.give(string(whole[len(whole)-given:]))
}

// other adds a page of another stream.
func (m *madeFile) other(serial uint32, flags byte, body string) {
	m.add(serial, flags, body, len(body))
}

// from returns the offsets of the bytes of the FLAC stream that are not before an offset.
func (m *madeFile) from(offset int64) []int64 {
	at, _ := slices.BinarySearch(m.given, offset)

	return m.given[at:]
}

// check reads the file from its start, all at once and one byte at a time. It must give every byte of the FLAC stream
// and no others.
func (m *madeFile) check(t *testing.T) {
	t.Helper()

	for _, source := range []io.Reader{bytes.NewReader(m.data), iotest.OneByteReader(bytes.NewReader(m.data))} {
		assert.Equal(t, m.given, collect(t, m.data, startReader(source).all))
	}
}

// linkFile returns a file with a link of two streams, junk and damage. It ends with a full page of either stream.
func linkFile() *madeFile {
	made := new(madeFile)

	made.other(otherSerial, flagFirst, "other")
	made.add(flacSerial, flagFirst, first, mappingSize)
	made.add(flacSerial, 0, "\x04tags", 0)
	made.other(otherSerial, 0, strings.Repeat("o", 300))
	made.add(flacSerial, 0, "", 0)
	made.add(flacSerial, 0, "\xff\xf8frame", 0)
	made.give("junk")
	made.add(flacSerial, flagContinued, "more", 0)
	made.other(otherSerial, 0, strings.Repeat("o", maxSegments*maxSegments))
	made.add(flacSerial, 0, "\xff\xf8"+strings.Repeat("f", maxSegments*maxSegments-2), 0)

	return made
}

// chainFile returns a file with a link of a FLAC stream and another stream, then two links with a FLAC stream each.
func chainFile() *madeFile {
	made := new(madeFile)

	made.add(flacSerial, flagFirst, first, mappingSize)
	made.other(otherSerial, flagFirst, "other")
	made.add(flacSerial, 0, "\xff\xf8one", 0)
	made.other(otherSerial, 0, "other")

	for _, serial := range []uint32{secondSerial, thirdSerial} {
		made.add(serial, flagFirst, first, mappingSize)
		made.add(serial, 0, "\xff\xf8two", 0)
		made.add(serial, 0, "\xff\xf8three", 0)
	}

	return made
}

// filmStart returns the start of a file with a video beside the FLAC stream, up to the first page with audio.
func filmStart() []byte {
	return slices.Concat(
		flactest.OggPacket(otherSerial, flagFirst, "other"), flactest.OggPacket(flacSerial, flagFirst, first),
		flactest.OggPacket(flacSerial, 0, audio),
	)
}

// startReader returns a reader that starts at the first byte of a file.
func startReader(source io.Reader) *Reader {
	return NewReader(source, nil, 0, nil)
}

// move moves a reader and its file.
func move(t *testing.T, reader *Reader, file io.Seeker, offset int64) {
	t.Helper()

	_, err := file.Seek(reader.MoveTo(offset), io.SeekStart)
	require.NoError(t, err)
}

// collect reads parts until the end, and goes on after every other error. It checks their bytes against those of the
// file, and returns the offset of each byte.
func collect(t *testing.T, data []byte, read func() (Part, error)) []int64 {
	t.Helper()

	var offsets []int64

	for {
		part, err := read()

		switch {
		case errors.Is(err, flactest.ErrBroken):
			continue
		case err != nil:
			require.Equal(t, io.EOF, err)

			return offsets
		default:
		}

		require.NotEmpty(t, part.Data)
		require.Equal(t, data[part.Offset:part.Offset+int64(len(part.Data))], part.Data)

		for at := range part.Data {
			offsets = append(offsets, part.Offset+int64(at))
		}
	}
}

// collectBytes reads parts until the end, and goes on after a failed read. It returns their bytes.
func collectBytes(t *testing.T, data []byte, read func() (Part, error)) string {
	t.Helper()

	offsets := collect(t, data, read)

	got := make([]byte, 0, len(offsets))
	for _, offset := range offsets {
		got = append(got, data[offset])
	}

	return string(got)
}

// at returns an intact page of 100 bytes that starts at an offset.
func at(start int64, serial uint32, flags byte, body string) page {
	return page{segments: nil, body: []byte(body), end: start + 100, size: 100, serial: serial, flags: flags, intact: true, stray: false}
}

// damaged returns the same page with a wrong checksum.
func damaged(next page) page {
	next.intact = false

	return next
}

// junk returns bytes outside the pages, from one offset up to another.
func junk(start, end int64) page {
	return page{segments: nil, body: nil, end: end, size: int(end - start), serial: 0, flags: 0, intact: false, stray: true}
}

// takes checks that the stream goes on up to a page, and reports whether the page belongs to it.
func takes(t *testing.T, met *links, next page) bool {
	t.Helper()

	ours, err := met.meet(next)
	require.NoError(t, err)

	return ours
}

// confine makes the FLAC stream end with the link around an offset.
func confine(met *links, offset int64) {
	reader := new(Reader)
	reader.links = *met

	reader.Confine(offset)

	met.ending = reader.links.ending
}
