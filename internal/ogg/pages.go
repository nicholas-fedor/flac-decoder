// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// pages cuts an Ogg stream into its pages.
type pages struct {
	// source is the Ogg stream.
	source io.Reader
	// find finds the first frame among some bytes, or is nil when none counts.
	find func(data []byte, ended bool) (int, bool)
	// buffer holds the bytes read of the stream. It grows once a page needs more room than it has.
	buffer *bufio.Reader
	// offset is the offset in the file of the first byte in the buffer.
	offset int64
	// checked is the offset after the bytes whose checksum has shown that they are no page.
	checked int64
	// used is the number of bytes at the start of the buffer that the reader has used.
	used int
	// mirror is where a checksum reverses bytes.
	mirror [mirrorSize]byte
	// ended reports whether no bytes were left when the next page was last asked for.
	ended bool
}

// Sizes of the buffer.
const (
	// ReadSize is the number of bytes that a reader of the audio asks its source for at once. A move reads that many
	// before it can find a page. The largest page and the start of the next one fit in them.
	ReadSize = 64 << 10
	// metadataReadSize is the number of bytes that a reader of the metadata alone asks its source for at first. A page
	// with the 8 KiB of padding that encoders often write fits in them.
	metadataReadSize = 16 << 10
)

// newPages returns the pages of an Ogg stream.
//
// Parameters:
//   - source: the Ogg stream, after the bytes in head.
//   - head: the bytes read of it before.
//   - offset: the offset in the file of the first of them.
//   - find: finds the first frame among some bytes, or is nil when only the metadata counts. The buffer then starts
//     small.
//
// Returns:
//   - pages: the pages.
func newPages(source io.Reader, head []byte, offset int64, find func(data []byte, ended bool) (int, bool)) pages {
	size := ReadSize
	if find == nil {
		size = metadataReadSize
	}

	return pages{
		source: source, find: find, buffer: bufio.NewReaderSize(io.MultiReader(bytes.NewReader(head), source), size),
		offset: offset, checked: 0, used: 0, mirror: [mirrorSize]byte{}, ended: false,
	}
}

// extent reads the sizes of the page that the buffer starts with.
//
// Parameters:
//   - segments: the number of its segments.
//
// Returns:
//   - header: the size of its header in bytes.
//   - whole: the size of the whole page in bytes.
//   - err: an error from the source.
//
//nolint:nonamedreturns // Same-type returns need names.
func (p *pages) extent(segments int) (header, whole int, err error) {
	header = headerSize + segments

	data, err := p.peek(header)
	if err != nil {
		return 0, 0, err
	}

	whole = header

	for _, segment := range data[headerSize:] {
		whole += int(segment)
	}

	return header, whole, nil
}

// followed reports whether a page is followed directly by another page or by the end of the file. Bytes that reach
// the end are no page when another one starts among them.
//
// Parameters:
//   - size: the size of the page in bytes.
//
// Returns:
//   - bool: whether one does.
//   - error: an error from the source.
func (p *pages) followed(size int) (bool, error) {
	data, err := p.peek(size + len(Capture))
	if len(data) <= size {
		return !bytes.Contains(data[len(Capture):], []byte(Capture)), err
	}

	return bytes.HasPrefix(data[size:], []byte(Capture)), err
}

// frame finds the first frame among some bytes. There is none for a reader of the metadata.
//
// Parameters:
//   - head: the bytes.
//   - ended: whether a frame header that they end inside counts.
//
// Returns:
//   - int: the offset where a frame can start, or the number of bytes when none can.
//   - bool: whether one does.
func (p *pages) frame(head []byte, ended bool) (int, bool) {
	if p.find == nil {
		return len(head), false
	}

	return p.find(head, ended)
}

// gap finds where the next page can start, at least one byte ahead.
//
// Returns:
//   - int: the number of bytes before it.
//   - bool: whether the start of a page shows there. Otherwise more bytes can follow those before it.
func (p *pages) gap() (int, bool) {
	head, _ := p.buffer.Peek(p.buffer.Buffered()) //nolint:errcheck // The buffer holds these bytes.
	at, found := Find(head[1:])

	return at + 1, found
}

// loose reports whether the first bytes of what comes next show that they belong to no page, and that the first of them
// need not wait for more. The start of a page after them shows it, and so does a whole frame header. So does a first
// byte that can start neither.
//
// Parameters:
//   - head: the bytes, at most as many as a page header has.
//
// Returns:
//   - bool: whether they do.
func (p *pages) loose(head []byte) bool {
	at, found := Find(head)
	if found {
		return at > 0
	}

	first, framed := p.frame(head, false)
	if at < len(head) {
		// A page that starts at the end can cut a frame header before it. That header still counts.
		first, _ = p.frame(head[:at], false)
	}

	return framed || first > 0
}

// moveTo goes to an offset in the file. The caller then has to move the source there.
//
// Parameters:
//   - offset: the offset.
func (p *pages) moveTo(offset int64) {
	p.offset, p.checked, p.used, p.ended = offset, 0, 0, false

	p.buffer.Reset(p.source)
}

// next returns the next page. It stays the next one until its bytes are used.
//
// Returns:
//   - page: the page, or the bytes before the next one.
//   - error: [io.EOF] when no bytes are left, or an error from the source.
func (p *pages) next() (page, error) {
	var none page

	_, _ = p.buffer.Discard(p.used) //nolint:errcheck // The buffer holds these bytes.

	p.offset += int64(p.used)

	p.used = 0

	head, loose, err := p.start()

	p.ended = err == nil && len(head) == 0

	switch {
	case err != nil:
		return none, err
	case p.ended:
		return none, io.EOF
	case !loose && len(head) < headerSize:
		return p.rest(head), nil
	case loose || !bytes.HasPrefix(head, []byte(Capture+version)):
		size, found := p.gap()

		// The last bytes of a whole frame header can look like the start of a page. The rest of it still shows a frame.
		return p.stray(size, found || loose), nil
	default:
	}

	return p.read(int(head[segmentsAt]))
}

// peek returns the next bytes without using them. They stay valid until the next call, which can move them.
//
// Parameters:
//   - count: the number of bytes, at most 64 KiB.
//
// Returns:
//   - []byte: the bytes. There are fewer only at the end of the file.
//   - error: an error from the source.
func (p *pages) peek(count int) ([]byte, error) {
	if count > p.buffer.Size() {
		// The larger buffer first takes the bytes that the smaller one holds.
		p.buffer = bufio.NewReaderSize(p.buffer, ReadSize)
	}

	data, err := p.buffer.Peek(count)
	if err != nil && !errors.Is(err, io.EOF) {
		return data, fmt.Errorf("read page: %w", err)
	}

	return data, nil
}

// prove finds out whether bytes that look like a page are one.
//
// The checksum of a page shows it. So does another page right after it, even when the page is damaged. Bytes
// whose checksum has failed once are not checked again unless another page comes after them. Without that, a
// crafted file could make the reader check the same bytes thousands of times.
//
// Parameters:
//   - size: the size of the page in bytes, by its header.
//
// Returns:
//   - intact: whether the checksum matches.
//   - whole: whether the bytes are a page.
//   - err: an error from the source.
//
//nolint:nonamedreturns // Same-type returns need names.
func (p *pages) prove(size int) (intact, whole bool, err error) {
	failed := p.offset < p.checked
	if failed {
		whole, err = p.followed(size)
		if err != nil || !whole {
			return false, false, err
		}
	}

	data, err := p.peek(size)
	if err != nil {
		return false, false, err
	}

	intact = len(data) == size && checksum(data, &p.mirror) == binary.LittleEndian.Uint32(data[checksumAt:])
	if intact || failed {
		return intact, true, nil
	}

	whole, err = p.followed(size)
	if err == nil && !whole {
		p.checked = p.offset + int64(size)
	}

	return false, whole, err
}

// read reads the page whose header the buffer starts with.
//
// Parameters:
//   - segments: the number of segments in the header.
//
// Returns:
//   - page: the page, or the bytes before the next one when the header is not that of a page.
//   - error: an error from the source.
func (p *pages) read(segments int) (page, error) {
	var none page

	header, size, err := p.extent(segments)
	if err != nil {
		return none, err
	}

	intact, whole, err := p.prove(size)
	if err != nil {
		return none, err
	}

	data, err := p.peek(size)
	if err != nil || !whole {
		return p.stray(p.gap()), err
	}

	header = min(header, len(data))

	return page{
		segments: data[headerSize:header], body: data[header:], end: p.offset + int64(len(data)), size: len(data),
		serial: binary.LittleEndian.Uint32(data[serialAt:]), flags: data[flagsAt], intact: intact, stray: false,
		framed: false, cut: len(data) < size,
	}, nil
}

// rest returns the last bytes of the file, when they are too few for a page header.
//
// The start of a page header stays whole, although a frame could start inside it. It then still shows that the file
// ends inside a page.
//
// Parameters:
//   - head: the bytes, at least one.
//
// Returns:
//   - page: the bytes, or those before the start of a frame among them.
func (p *pages) rest(head []byte) page {
	if at, _ := Find(head); at > 0 {
		return p.stray(len(head), true)
	}

	return page{
		segments: nil, body: head, end: p.offset + int64(len(head)), size: len(head), serial: 0, flags: flagContinued,
		intact: false, stray: true, framed: false, cut: true,
	}
}

// start reads until it shows what comes next. As many bytes as a page header has always show it. Fewer do when the
// first ones belong to no page. It asks for no byte more, since the source can be slow to give it, or fail.
//
// Returns:
//   - head: the bytes. There are fewer than in a page header only when the first ones belong to no page, or when the
//     file ends.
//   - loose: whether the first ones belong to no page.
//   - err: an error from the source.
//
//nolint:nonamedreturns // The returns need names.
func (p *pages) start() (head []byte, loose bool, err error) {
	for count := 1; ; count++ {
		count = min(max(count, p.buffer.Buffered()), headerSize)

		head, err = p.peek(count)
		if err != nil {
			return nil, false, err
		}

		loose = p.loose(head)
		if loose || len(head) < count || count == headerSize {
			return head, loose, nil
		}
	}
}

// stray returns the bytes up to where the next page or a frame can start. When they start with a frame, they go on to
// the next page.
//
// A frame header that the bytes read so far cut is left to the next call. That call has all of it, up to the next page
// or the end of the file.
//
// Parameters:
//   - size: the number of bytes up to the next page, as far as they are read.
//   - ended: whether a frame header that they end inside counts. It does when a page or the end of the file comes right
//     after them, and when the bytes read so far show that it is whole.
//
// Returns:
//   - page: the bytes, at least one.
func (p *pages) stray(size int, ended bool) page {
	head, _ := p.buffer.Peek(size) //nolint:errcheck // The buffer holds these bytes.

	at, framed := p.frame(head, ended)
	if at > 0 {
		size, framed = at, false
	}

	return page{
		segments: nil, body: head[:size], end: p.offset + int64(size), size: size, serial: 0, flags: flagContinued,
		intact: false, stray: true, framed: framed, cut: false,
	}
}
