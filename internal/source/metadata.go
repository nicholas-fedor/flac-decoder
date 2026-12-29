// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"bytes"
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// latestShare makes the last quarter of a full buffer show whether the metadata has led into audio. That is room for
// many frames, so damage to one of them does not hide the others.
const latestShare = 4

// EndMetadata finds out whether the audio starts right after the metadata, and moves there when it does.
//
// Otherwise a wrong size can have led the metadata into the audio, so a search has to go over its bytes again. A file
// can read them again, so only a stream that cannot seek keeps them.
//
// From then on, offsets in the FLAC stream itself count from the end of the metadata. When it is damaged or
// missing, nothing shows where that is, so all of them are below 0.
//
// Parameters:
//   - start: where the metadata starts.
//   - damage: the error that reading the metadata has ended with, or nil.
//
// Returns:
//   - timeline.Place: where to search for the first frame. That is the end of the metadata when a frame header comes
//     there, and its start otherwise.
//   - error: [ErrRead]. The source has not moved then.
func (s *Source) EndMetadata(start timeline.Place, damage error) (timeline.Place, error) {
	end, omitted := s.stream+int64(s.ahead), int64(0)

	// A file reads the metadata again as a part of the stream, with the bytes between its pages.
	if s.Paged() && s.input.file != nil {
		omitted = s.pages.Omitted()
	}

	follows, err := s.startsFrame(s.ahead)
	if err != nil {
		return start, err
	}

	follows = follows && damage == nil

	if follows || s.input.file != nil {
		s.Pass(s.ahead)
	}

	if damage != nil {
		end += timeline.Unknown / 2 //nolint:mnd // Half of the range leaves room to count on.
	}

	start.Stream -= end + omitted
	s.stream -= end

	if follows {
		return s.Place(), nil
	}

	return start, nil
}

// Indexed reports whether the offsets in a seek table lead to the frames in the source. They do so only in a native
// file. An Ogg file has its page headers between the frames, and a stream that cannot seek has no use for them.
//
// Returns:
//   - bool: whether they do.
func (s *Source) Indexed() bool {
	return s.input.file != nil && s.pages == nil
}

// Read gives the next bytes of the metadata.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the number of bytes.
//   - error: [io.EOF] when the stream has ended, where the audio of an Ogg stream starts, or when the metadata has led
//     over 16 MiB of audio. Otherwise [ErrRead].
func (s *Source) Read(dst []byte) (int, error) {
	if s.ahead == s.buffer.Len() {
		err := s.fillMetadata()
		if err != nil {
			return 0, err
		}
	}

	read := copy(dst, s.buffer.Bytes()[s.ahead:])

	s.ahead += read

	return read, nil
}

// Seek moves forward in the metadata of a native file.
//
// Parameters:
//   - offset: the number of bytes to move, which can lead past the end of the file.
//   - whence: [io.SeekCurrent].
//
// Returns:
//   - int64: the offset in the file.
//   - error: [errors.ErrUnsupported] for any other whence, for a stream that cannot seek and for an Ogg stream,
//     whose pages do not show how far to move.
func (s *Source) Seek(offset int64, whence int) (int64, error) {
	if !s.Indexed() || whence != io.SeekCurrent {
		return 0, errors.ErrUnsupported
	}

	passed := int64(s.ahead) + offset

	s.MoveTo(timeline.Place{Offset: s.offset + passed, Sample: timeline.Unknown, Stream: s.stream + passed})

	return s.offset, nil
}

// fillMetadata reads once into the buffer, up to where the audio of an Ogg stream starts. The metadata has to have read
// every byte in the buffer.
//
// Returns:
//   - error: as fill, with [io.EOF] also where the audio starts, and when a full buffer shows that the metadata has led
//     into it.
func (s *Source) fillMetadata() error {
	// A file reads the pages again, so none of their bytes have to stay. Its metadata then never ends too early.
	if s.pages != nil && s.input.file != nil {
		s.Pass(s.ahead)
	}

	if s.held == landmarkNone {
		s.giveUp()
	}

	// Audio that a wrong size has led into goes on to the last byte read. Valid metadata can hold whole frames too, but
	// other bytes come after them.
	for s.full() {
		latest := s.buffer.Len() / latestShare
		if s.holdsStart(latest) || s.holdsAudio(s.buffer.Bytes()[s.buffer.Len()-latest:]) {
			return io.EOF
		}

		s.Pass(s.buffer.Len() - latest)
		s.giveUp()
	}

	if s.pages == nil {
		return s.fill(NoLimit)
	}

	return s.add(s.pages.Metadata())
}

// giveUp uses the bytes that a search for the first frame would pass over, so that a large picture does not stay in
// memory while the metadata is read.
func (s *Source) giveUp() {
	skipped, _, next := s.look(0)

	s.Pass(skipped)

	if next != landmarkCut {
		s.held = next
	}
}

// holdsAudio reports whether some of the unused bytes hold a whole frame with the header of the next one after it, or a
// page of an Ogg stream that the source has not gone into.
//
// Parameters:
//   - window: the bytes.
//
// Returns:
//   - bool: whether they do.
func (s *Source) holdsAudio(window []byte) bool {
	if s.pages == nil {
		_, paged := ogg.Find(window)
		if paged {
			return true
		}
	}

	at, _, found := frame.Find(window, nil)

	for found {
		window = window[at:]

		at, _, found = frame.Find(window[1:], nil)
		at++

		if found && frame.CheckCRC(window[:at]) {
			return true
		}
	}

	return false
}

// holdsStart reports whether the unused bytes hold the marker that is still to be found, and the metadata after it
// reaches the last of them. A tag with a wrong size has then led over the marker into a large block.
//
// Parameters:
//   - latest: how many bytes count as the last ones.
//
// Returns:
//   - bool: whether they do.
func (s *Source) holdsStart(latest int) bool {
	at, found := metadata.FindMarker(s.buffer.Bytes())
	if s.markers == NoLimit || !found {
		return false
	}

	rest := bytes.NewReader(s.buffer.Bytes()[at:])

	_, _ = metadata.Read(rest) //nolint:errcheck // Only how far the metadata goes counts.

	return rest.Len() < latest
}

// startsFrame reports whether a frame header comes after the metadata. It uses no bytes.
//
// Parameters:
//   - after: the number of unused bytes that the metadata takes.
//
// Returns:
//   - bool: whether one does.
//   - error: [ErrRead].
func (s *Source) startsFrame(after int) (bool, error) {
	for {
		_, err := frame.Parse(s.buffer.Bytes()[after:])
		if !errors.Is(err, frame.ErrShortHeader) {
			return err == nil, nil
		}

		err = s.fill(NoLimit)
		if errors.Is(err, io.EOF) {
			return false, nil
		}

		if err != nil {
			return false, err
		}
	}
}
