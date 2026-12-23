// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"bytes"
	"fmt"
)

// CueSheet holds the tracks of a disc or other places of interest in a stream.
type CueSheet struct {
	// Catalog is the media catalog number, or empty when there is none.
	Catalog string
	// Tracks holds the tracks, of which the last is the lead-out.
	Tracks []CueTrack
	// LeadIn is the number of samples before the first index point of the first track on the disc.
	LeadIn int64
	// CD reports whether the cue sheet is that of a CD.
	CD bool
}

// CueTrack is a track of a cue sheet.
type CueTrack struct {
	// ISRC is the International Standard Recording Code, or empty when there is none.
	ISRC string
	// Indexes holds the index points, of which the lead-out has none.
	Indexes []CueIndex
	// Offset is the index in the stream of the first sample of the track.
	Offset int64
	// Number is the track number, which for the lead-out is 170 on a CD and 255 otherwise.
	Number int
	// Data reports whether the track holds something other than audio.
	Data bool
	// PreEmphasis reports whether the audio has pre-emphasis.
	PreEmphasis bool
}

// CueIndex is an index point of a cue sheet's track.
type CueIndex struct {
	// Offset is the offset in samples from the start of the track.
	Offset int64
	// Number is the index point number, which is 0 for the pre-gap of a CD track.
	Number int
}

// Fields of a cue sheet.
//
// Zero bytes fill up a text field that is shorter than its size.
const (
	// catalogSize is the size of the media catalog number in bytes.
	catalogSize = 128
	// cueSheetReserved is the size in bytes of the reserved field before the number of tracks.
	cueSheetReserved = 258
	// isrcSize is the size of a track's ISRC in bytes.
	isrcSize = 12
	// trackReserved is the size in bytes of the reserved field before the number of index points.
	trackReserved = 13
	// indexReserved is the size in bytes of the reserved field that ends an index point.
	indexReserved = 3
)

// Flags of a cue sheet and its tracks.
const (
	// cdFlag marks the cue sheet of a CD.
	cdFlag = 0x80
	// dataFlag marks a track that holds something other than audio.
	dataFlag = 0x80
	// preEmphasisFlag marks a track with pre-emphasis.
	preEmphasisFlag = 0x40
)

// ParseCueSheet parses the body of a cue sheet block.
//
// Parameters:
//   - body: the block's body.
//
// Returns:
//   - CueSheet: the cue sheet.
//   - error: [ErrMalformed] when body holds no tracks or ends before the last one does, or when an
//     offset is above the largest int64.
func ParseCueSheet(body []byte) (CueSheet, error) {
	var sheet CueSheet

	data := fields{rest: body, malformed: false}

	sheet.Catalog = string(bytes.TrimRight(data.bytes(catalogSize), "\x00"))
	sheet.LeadIn = data.samples()
	sheet.CD = data.uint8()&cdFlag != 0

	data.bytes(cueSheetReserved)

	for range data.uint8() {
		sheet.Tracks = append(sheet.Tracks, parseTrack(&data))
	}

	// Every cue sheet has at least a lead-out track.
	if data.malformed || len(sheet.Tracks) == 0 {
		var none CueSheet

		return none, fmt.Errorf("parse cue sheet block of %d bytes: %w", len(body), ErrMalformed)
	}

	return sheet, nil
}

// parseTrack parses a track of a cue sheet.
//
// Parameters:
//   - data: the fields of the cue sheet from the track onward.
//
// Returns:
//   - CueTrack: the track.
func parseTrack(data *fields) CueTrack {
	var track CueTrack

	track.Offset = data.samples()
	track.Number = int(data.uint8())
	track.ISRC = string(bytes.TrimRight(data.bytes(isrcSize), "\x00"))

	flags := data.uint8()

	track.Data = flags&dataFlag != 0
	track.PreEmphasis = flags&preEmphasisFlag != 0

	data.bytes(trackReserved)

	for range data.uint8() {
		index := CueIndex{Offset: data.samples(), Number: int(data.uint8())}

		data.bytes(indexReserved)

		track.Indexes = append(track.Indexes, index)
	}

	return track
}
