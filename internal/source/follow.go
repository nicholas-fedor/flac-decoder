// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"errors"
	"io"
	"math"
	"slices"

	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// trust tells how far a search trusts that the next marker starts another stream.
type trust uint8

// lookahead reads the metadata of a later stream from the unused bytes. It uses none of them.
type lookahead struct {
	// source holds the bytes.
	source *Source
	// at is the number of unused bytes before the next read.
	at int
	// reads is the number of reads so far.
	reads int
}

// How far a search trusts that the next marker starts another stream.
const (
	// trustNone is after a move. The marker can be anywhere in the metadata of a stream.
	trustNone trust = iota
	// trustLittle is after a marker. The next one can be that of data inside the metadata, so that its own metadata has
	// to show whether it starts a stream.
	trustLittle
	// trustFull is after a frame, and at the end of metadata that a marker follows.
	trustFull
)

// Limits of following the metadata of another stream. Beyond them, the search goes over its bytes.
const (
	// maxFollowed is the most reads that it takes. A block takes at most two. Real streams have few blocks, but crafted
	// ones can have millions of empty blocks after every frame.
	maxFollowed = 256
	// maxAhead is the most bytes that it covers. A live stream would otherwise wait for up to 16 MiB when damage makes
	// a block look that large. Larger pictures seldom hold whole frames.
	maxAhead = 1 << 20
	// maxStrays is the most markers that lead nowhere before searches go past markers that can be in other data. Real
	// files have few of them. A crafted one can have thousands in each MiB. Each can have hundreds of blocks to follow,
	// and a search for the first frame then goes over up to 16 MiB again.
	maxStrays = 32
	// strayShare is the number of bytes that allow one more of them, since a live stream can go on for days.
	strayShare = 1 << 20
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

// addStray notes a marker whose metadata leads nowhere, up to the limit on such markers.
//
// Parameters:
//   - offset: the offset of the marker in the file.
func (s *Source) addStray(offset int64) {
	at, known := slices.BinarySearch(s.strays, offset)
	if !known && s.resumes(offset) == offset {
		s.strays = slices.Insert(s.strays, at, offset)
	}
}

// firstMarker returns where a marker can stop a search.
//
// Parameters:
//   - from: the number of unused bytes that the search leaves out.
//
// Returns:
//   - int: the number of bytes after those before the first place, or a number above every other one when no marker
//     stops the search.
func (s *Source) firstMarker(from int) int {
	switch {
	case s.offset >= s.markers && !s.afterMarker:
		return 0
	case s.opened != NoLimit:
		// The marker that the metadata has started with does not count.
		read, _ := s.places.before(s.resumes(s.opened))

		return max(int(read)-from, 0)
	default:
		return math.MaxInt
	}
}

// follows returns where a marker can start another stream whose STREAMINFO counts.
//
// Returns:
//   - int64: the offset in the file from which on one can, or [NoLimit] when none does or the search is to stop.
func (s *Source) follows() int64 {
	switch {
	case s.stopped():
		return NoLimit
	case s.trust == trustFull:
		return 0
	case s.trust == trustLittle:
		return max(s.released, s.resumes(s.offset))
	default:
		return NoLimit
	}
}

// judgeMarker finds out whether the marker that the unused bytes start with is that of a stream.
//
// While the first frame of a stream is still to come, a later marker only is when its own metadata leads to a frame or
// to another stream. Otherwise it can be one inside damaged metadata, and no search stops there again.
//
// Returns:
//   - landmark: a marker, or one inside other data.
//   - error: [ErrRead].
func (s *Source) judgeMarker() (landmark, error) {
	if s.opened == NoLimit {
		return landmarkMarker, nil
	}

	_, next, err := s.leads()
	if err != nil || next != landmarkNone {
		return landmarkMarker, err
	}

	s.opened = s.offset + 1

	return landmarkPassed, nil
}

// leads follows the metadata after the marker that the unused bytes start with. It uses none of them.
//
// It notes a marker that leads nowhere, and does not follow that one again.
//
// Returns:
//   - int: the number of bytes to go past. That is the marker and the metadata, or one byte when nothing comes next.
//   - landmark: a frame header, a damaged one or the marker of another stream, when one comes right after the last
//     block. When nothing does, a size in the metadata can be wrong, or the marker can be one in other data.
//   - error: [ErrRead].
func (s *Source) leads() (int, landmark, error) {
	_, known := slices.BinarySearch(s.strays, s.offset)
	if known {
		return 1, landmarkNone, nil
	}

	ahead, next := lookahead{source: s, at: 0, reads: 0}, landmarkNone

	_, err := metadata.Read(&ahead, metadata.TypeStreamInfo)
	if err == nil {
		next, err = s.comesNext(ahead.at)
	}

	switch {
	case errors.Is(err, ErrRead):
		return 0, landmarkNone, err
	case next == landmarkNone:
		// The search goes over damaged metadata.
		s.addStray(s.offset)

		return 1, landmarkNone, nil
	default:
		return ahead.at, next, nil
	}
}

// passStart notes the STREAMINFO of another stream, whose marker the unused bytes start with, and passes the first byte
// of that marker. After the end of the stream that the file starts with, it also moves to what comes right after the
// metadata. That is the first frame of the other stream, or the marker of the next one when it has no audio.
//
// A marker that can be one in other data only counts when its own metadata leads to a frame or to another stream.
//
// When nothing comes right after the metadata, a size in it can be wrong. The search then has to go over its bytes, so
// only that first byte is used.
//
// Returns:
//   - error: [ErrRead].
func (s *Source) passStart() error {
	info, err := s.startInfo()
	if err != nil {
		return err
	}

	size, next := 1, landmarkNone

	if s.offset >= s.released {
		size, next, err = s.leads()
		if err != nil {
			return err
		}
	}

	if s.trust == trustFull || next != landmarkNone {
		s.declared = info
	}

	s.trust = trustLittle
	if next == landmarkMarker {
		s.trust = trustFull
	}

	s.Pass(size)

	return nil
}

// resumes returns where searches follow a marker that can be in other data, from an offset on.
//
// Before such a marker, there can be 32 that lead nowhere, and one more for each MiB of the file. This only depends on
// the place, so a file plays the same way again after a move.
//
// Parameters:
//   - offset: the offset in the file.
//
// Returns:
//   - int64: the offset itself, or the first later one where the limit allows another marker.
func (s *Source) resumes(offset int64) int64 {
	for {
		before, _ := slices.BinarySearch(s.strays, offset)

		next := (int64(before) - maxStrays + 1) * strayShare
		if next <= offset {
			return offset
		}

		offset = next
	}
}
