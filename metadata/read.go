// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
)

// blockHeader is a parsed metadata block header.
type blockHeader struct {
	// size is the size of the block's body in bytes.
	size int64
	// kind is the block's type.
	kind Type
	// last reports whether the audio follows the block.
	last bool
}

// input reads metadata from the start of a stream.
type input struct {
	// reader is the stream.
	reader io.Reader
	// head holds the bytes read of the next header, or nothing once they prove to be metadata.
	head []byte
}

// follower is a reader that acts on what [Read] finds in it.
type follower interface {
	// FoundMarker tells the reader that the bytes read last are the marker that starts the stream.
	FoundMarker()
	// Unwrap makes the next bytes those of the FLAC stream inside an Ogg stream.
	//
	// Parameters:
	//   - head: the bytes read last, from the start of the Ogg stream.
	Unwrap(head []byte)
	// Indexed reports whether the offsets in a seek table lead to the frames in the reader. When they do not, [Read]
	// gives only the first point.
	Indexed() bool
}

// Metadata block headers.
const (
	// marker starts a stream.
	marker = "fLaC"
	// blockHeaderSize is the size of a block header in bytes.
	blockHeaderSize = 4
	// lastShift is the shift of the last-block flag in the 32-bit header.
	lastShift = 31
	// typeShift is the shift of the block type.
	typeShift = 24
	// typeBits masks the shifted block type.
	typeBits = 0x7f
	// sizeBits masks the size of the body.
	sizeBits = 1<<typeShift - 1
)

// Buffers for the bodies of blocks.
const (
	// firstBuffer is the size in bytes of the first buffer, unless the body is smaller.
	firstBuffer = 4096
	// bufferGrowth is how many times larger the next buffer is than the full one before it.
	bufferGrowth = 4
)

// FindMarker finds the marker that starts a stream in window.
//
// Other bytes can come before a stream. A program that expects them can search for the marker and
// give [Read] the stream from there. Other data can hold the same four bytes, as an MP4 file does, so
// the header of a STREAMINFO block has to follow them. In an Ogg file, the marker is inside a page, and Read needs
// the file from the start of that page.
//
// Parameters:
//   - window: the bytes to search.
//
// Returns:
//   - int: the offset of the marker, or else the offset where a search of a longer window starts
//     again.
//   - bool: whether the marker was found.
func FindMarker(window []byte) (int, bool) {
	for at := 0; ; at += len(marker) {
		skipped := bytes.Index(window[at:], []byte(marker))
		if skipped < 0 {
			// The window can end inside the marker.
			return max(len(window)-len(marker)+1, at), false
		}

		at += skipped

		head := window[at+len(marker):]
		if len(head) < blockHeaderSize {
			return at, false
		}

		// STREAMINFO has type 0, so without the last-block flag only the size is left.
		if binary.BigEndian.Uint32(head)&^(1<<lastShift) == streamInfoSize {
			return at, true
		}
	}
}

// Read reads the metadata blocks at the start of a stream.
//
// It steps over ID3v2 tags before the stream's marker, and over blocks of types it is not asked for.
// It seeks past them when r is an [io.Seeker] that can seek, and reads past them otherwise. On
// success it has read r up to the first audio frame.
//
// It also reads the metadata of a FLAC stream inside an Ogg stream. It reads that one in larger pieces, so r is
// then some way past the metadata.
//
// Damage costs as little as possible. A block with malformed contents is left out, and its type is
// listed in Malformed. A stream can hold only one STREAMINFO, one seek table and one Vorbis comment,
// so Read keeps the first good one of each. When the blocks cannot be followed to the last one, Read
// returns what it has read along with an error.
//
// After [ErrNoMarker] or [ErrMalformed], the audio can start in Excess and go on in r, unless r is an Ogg
// stream.
//
// Parameters:
//   - r: the stream, from its start.
//   - types: the types of the blocks to read, or none to read every type.
//
// Returns:
//   - Blocks: the contents of the blocks.
//   - error: [ErrNoMarker], [ErrMalformed] when a block has the forbidden type 127 or a page of an Ogg stream comes in
//     its place, [io.ErrUnexpectedEOF] when r ends before the last block does, or an error from r.
func Read(r io.Reader, types ...Type) (Blocks, error) {
	var blocks Blocks

	source := input{reader: r, head: nil}

	err := source.readMarker()
	if err != nil {
		blocks.Excess = source.head

		return blocks, err
	}

	wanted := selectTypes(types)

	for {
		head, err := source.header()
		if err != nil {
			blocks.Excess = source.head

			return blocks, err
		}

		if wanted[head.kind] {
			var body []byte

			kept := source.kept(head)

			body, err = source.body(kept)
			if err == nil {
				err = source.skip(head.size - kept)
			}

			if err == nil {
				wanted[head.kind] = blocks.add(head.kind, body)
			}
		} else {
			err = source.skip(head.size)
		}

		if err != nil || head.last {
			return blocks, err
		}
	}
}

// body reads the body of a block.
//
// Parameters:
//   - size: the size of the body in bytes.
//
// Returns:
//   - []byte: the body.
//   - error: [io.ErrUnexpectedEOF], or an error from the reader.
func (i *input) body(size int64) ([]byte, error) {
	var body []byte

	// The buffer grows with the bytes that arrive, so a size that the stream does not hold
	// allocates little.
	for int64(len(body)) < size {
		filled := len(body)
		full := int(min(size, max(firstBuffer, int64(filled)*bufferGrowth)))

		body = slices.Grow(body, full-filled)[:full]

		_, err := io.ReadFull(i.reader, body[filled:])
		if err != nil {
			return nil, readError(err)
		}
	}

	return body, nil
}

// extendHead reads more bytes of the next header.
//
// Parameters:
//   - size: the number of bytes.
//
// Returns:
//   - error: [io.ErrUnexpectedEOF] when the stream ends first, or an error from the reader.
func (i *input) extendHead(size int) error {
	filled := len(i.head)

	i.head = slices.Grow(i.head, size)[:filled+size]

	read, err := io.ReadFull(i.reader, i.head[filled:])

	i.head = i.head[:filled+read]

	return readError(err)
}

// header reads a block header.
//
// Returns:
//   - blockHeader: the header.
//   - error: [ErrMalformed] for the forbidden type and for a page of an Ogg stream, [io.ErrUnexpectedEOF], or an
//     error from the reader.
func (i *input) header() (blockHeader, error) {
	var none blockHeader

	err := i.extendHead(blockHeaderSize)
	if err != nil {
		return none, err
	}

	word := binary.BigEndian.Uint32(i.head)
	parsed := blockHeader{
		size: int64(word & sizeBits),
		kind: Type(word >> typeShift & typeBits),
		last: word>>lastShift == 1,
	}

	if parsed.kind == typeForbidden {
		return none, fmt.Errorf("metadata block of type %d: %w", typeForbidden, ErrMalformed)
	}

	// Damage can hide the page that the marker is in. The next page then comes here, and reads as a reserved block of
	// 6.7 MB. A live stream would take minutes to give that much.
	if string(i.head) == ogg.Capture {
		return none, fmt.Errorf("page in the place of a metadata block: %w", ErrMalformed)
	}

	i.head = i.head[:0]

	return parsed, nil
}

// kept returns how much of a block to read. The rest of it is passed over.
//
// Parameters:
//   - head: the block's header.
//
// Returns:
//   - int64: the number of bytes. It is the size of one point for a seek table whose offsets do not lead to the frames.
func (i *input) kept(head blockHeader) int64 {
	source, ok := i.reader.(follower)
	if ok && head.kind == TypeSeekTable && !source.Indexed() {
		return min(head.size, seekPointSize)
	}

	return head.size
}

// readMarker reads the stream's marker and the ID3v2 tags before it. In an Ogg stream, it goes on with the
// FLAC stream inside.
//
// Returns:
//   - error: [ErrNoMarker] when something else comes first, or an error from the reader.
func (i *input) readMarker() error {
	for unwrapped := false; ; {
		err := i.extendHead(len(marker))
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return ErrNoMarker
		}

		if err != nil {
			return err
		}

		switch {
		case string(i.head) == marker:
			i.head = i.head[:0]

			source, ok := i.reader.(follower)
			if ok {
				source.FoundMarker()
			}

			return nil
		case string(i.head) == ogg.Capture && !unwrapped:
			i.unwrap()

			unwrapped = true
		default:
			err = i.skipID3()
			if err != nil {
				return err
			}
		}
	}
}

// skip moves past bytes of the stream.
//
// Parameters:
//   - size: the number of bytes.
//
// Returns:
//   - error: [io.ErrUnexpectedEOF] when the stream ends first, or an error from the reader.
func (i *input) skip(size int64) error {
	// A seek past the end of a file succeeds, so the last byte is read to prove it is there. A pipe
	// has a Seek method that fails and moves nothing.
	seeker, ok := i.reader.(io.Seeker)
	if ok && size > 1 {
		_, err := seeker.Seek(size-1, io.SeekCurrent)
		if err == nil {
			size = 1
		}
	}

	_, err := io.CopyN(io.Discard, i.reader, size)

	return readError(err)
}

// skipID3 moves past an ID3v2 tag.
//
// Returns:
//   - error: [ErrNoMarker] when something else comes next, [io.ErrUnexpectedEOF] when the stream ends first,
//     or an error from the reader.
func (i *input) skipID3() error {
	if string(i.head[:len(id3Magic)]) != id3Magic {
		return ErrNoMarker
	}

	err := i.extendHead(id3HeaderSize - len(marker))
	if err != nil {
		return err
	}

	rest, ok := id3Rest(i.head)
	if !ok {
		return ErrNoMarker
	}

	i.head = i.head[:0]

	return i.skip(rest)
}

// unwrap goes on with the FLAC stream inside the Ogg stream that the bytes read last start.
func (i *input) unwrap() {
	source, ok := i.reader.(follower)
	if ok {
		source.Unwrap(i.head)
	} else {
		i.reader = ogg.NewReader(i.reader, i.head, 0, nil)
	}

	i.head = nil
}

// readError describes an error of the stream.
//
// Parameters:
//   - err: the error of a read, or nil.
//
// Returns:
//   - error: [io.ErrUnexpectedEOF] when the stream ended, the error itself, or nil.
func readError(err error) error {
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}

	if err != nil {
		return fmt.Errorf("read metadata: %w", err)
	}

	return nil
}
