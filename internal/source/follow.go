// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// lookahead reads the metadata of a later stream from the unused bytes. It uses none of them.
type lookahead struct {
	// source holds the bytes.
	source *Source
	// at is the number of unused bytes before the next read.
	at int
	// reads is the number of reads so far.
	reads int
}

// Limits of following the metadata of a later stream. Beyond them, the search goes over its bytes.
const (
	// maxFollowed is the most reads that it takes. A block takes at most two. Real streams have few blocks, but crafted
	// ones can have millions of empty blocks after every frame.
	maxFollowed = 256
	// maxAhead is the most bytes that it covers. A live stream would otherwise wait for up to 16 MiB when damage makes
	// a block look that large. Larger pictures seldom hold whole frames.
	maxAhead = 1 << 20
)

// errTooFar means that the metadata of a later stream is too large to follow or has too many blocks.
var errTooFar = errors.New("metadata too large to follow")

// Read gives the next bytes of the metadata. It fills dst, however few bytes the stream gives at a time.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the size of dst, or 0 with an error.
//   - error: [io.EOF] when the stream ends first, [ErrRead], or an error when the metadata is too large to follow.
func (l *lookahead) Read(dst []byte) (int, error) {
	l.reads++
	if l.reads > maxFollowed || l.at+len(dst) > maxAhead {
		return 0, errTooFar
	}

	for l.source.buffer.Len() < l.at+len(dst) {
		_, err := l.source.More()
		if err != nil {
			return 0, err
		}
	}

	read := copy(dst, l.source.buffer.Bytes()[l.at:])

	l.at += read

	return read, nil
}

// Seek moves forward in the metadata.
//
// Parameters:
//   - offset: the number of bytes to move, which can lead past the end of the stream.
//   - whence: [io.SeekCurrent].
//
// Returns:
//   - int64: the number of unused bytes before the next read.
//   - error: [errors.ErrUnsupported] for any other whence.
func (l *lookahead) Seek(offset int64, whence int) (int64, error) {
	if whence != io.SeekCurrent {
		return 0, errors.ErrUnsupported
	}

	l.at += int(offset)

	return int64(l.at), nil
}

// passStart notes the STREAMINFO of another stream, whose marker the unused bytes start with. After the end of the
// stream that the file starts with, it also moves to the first frame of the other one.
//
// Returns:
//   - error: [ErrRead].
func (s *Source) passStart() error {
	info, err := s.startInfo()
	if err != nil {
		return err
	}

	s.framed, s.declared = false, info

	if s.offset < s.released {
		return nil
	}

	return s.passBlocks()
}

// passBlocks moves past the metadata that the unused bytes start with, when a frame header comes right after it.
//
// Otherwise a size in the metadata can be wrong. The search then has to go over its bytes, so none of them are used.
//
// Returns:
//   - error: [ErrRead].
func (s *Source) passBlocks() error {
	ahead := lookahead{source: s, at: 0, reads: 0}

	_, err := metadata.Read(&ahead, metadata.TypeStreamInfo)

	switch {
	case errors.Is(err, ErrRead):
		return err //nolint:wrapcheck // It is an error of the source itself.
	case err != nil:
		return nil //nolint:nilerr // The search goes over damaged metadata.
	default:
	}

	follows, err := s.startsFrame(ahead.at)
	if follows {
		s.Pass(ahead.at)
	}

	return err
}
