// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import "encoding/binary"

// CueSheet holds the raw field values of a cue sheet block.
type CueSheet struct {
	// Catalog is the media catalog number.
	Catalog string
	// Tracks holds the tracks.
	Tracks []CueTrack
	// LeadIn is the number of lead-in samples.
	LeadIn uint64
	// Flags is the byte that holds the CD flag.
	Flags byte
}

// CueTrack holds the raw field values of a cue sheet track.
type CueTrack struct {
	// ISRC is the track's ISRC.
	ISRC string
	// Indexes holds the index points.
	Indexes []CueIndex
	// Offset is the track offset.
	Offset uint64
	// Number is the track number.
	Number byte
	// Flags is the byte that holds the track type and the pre-emphasis flag.
	Flags byte
}

// CueIndex holds the raw field values of a cue sheet track's index point.
type CueIndex struct {
	// Offset is the offset from the start of the track.
	Offset uint64
	// Number is the index point number.
	Number byte
}

// Flags of a cue sheet and its tracks.
const (
	// CueCD marks the cue sheet of a CD.
	CueCD = 0x80
	// CueData marks a track that does not hold audio.
	CueData = 0x80
	// CuePreEmphasis marks a track with pre-emphasis.
	CuePreEmphasis = 0x40
)

// Sizes of cue sheet fields in bytes.
const (
	// catalogSize is the size of the media catalog number.
	catalogSize = 128
	// sheetReserved is the size of the reserved field of a cue sheet.
	sheetReserved = 258
	// isrcSize is the size of an ISRC.
	isrcSize = 12
	// trackReserved is the size of the reserved field of a track.
	trackReserved = 13
	// indexReserved is the size of the reserved field of an index point.
	indexReserved = 3
)

// Bytes encodes the body of the block.
//
// Returns:
//   - []byte: the body.
func (s CueSheet) Bytes() []byte {
	out := append([]byte(s.Catalog), make([]byte, catalogSize-len(s.Catalog))...)

	out = binary.BigEndian.AppendUint64(out, s.LeadIn)
	out = append(out, s.Flags)
	out = append(out, make([]byte, sheetReserved)...)
	out = append(out, byte(len(s.Tracks)&byteMask))

	for _, track := range s.Tracks {
		out = binary.BigEndian.AppendUint64(out, track.Offset)
		out = append(out, track.Number)
		out = append(append(out, track.ISRC...), make([]byte, isrcSize-len(track.ISRC))...)
		out = append(append(out, track.Flags), make([]byte, trackReserved)...)
		out = append(out, byte(len(track.Indexes)&byteMask))

		for _, index := range track.Indexes {
			out = binary.BigEndian.AppendUint64(out, index.Offset)
			out = append(append(out, index.Number), make([]byte, indexReserved)...)
		}
	}

	return out
}
