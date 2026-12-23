// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"errors"
	"slices"
)

// Type is the type of a metadata block.
type Type uint8

// Blocks holds the contents of a stream's metadata blocks.
type Blocks struct {
	// VorbisComment holds the tags, or is the zero VorbisComment when there are none.
	VorbisComment VorbisComment
	// SeekTable holds the seek points, or is nil when there is no seek table.
	SeekTable []SeekPoint
	// Applications holds the application blocks in the order of the stream.
	Applications []Application
	// CueSheets holds the cue sheets in the order of the stream.
	CueSheets []CueSheet
	// Pictures holds the pictures in the order of the stream.
	Pictures []Picture
	// Malformed holds the type of each block that was left out because its contents are damaged.
	Malformed []Type
	// Excess holds the bytes read last when they are not metadata, or is empty when there are none.
	// The audio can start within them.
	Excess []byte
	// StreamInfo describes the audio, or is the zero StreamInfo when the stream does not hold it.
	//
	// Channels is never 0 in a StreamInfo that the stream holds.
	StreamInfo StreamInfo
}

// Block types.
const (
	// TypeStreamInfo is the type of the block that describes the audio.
	TypeStreamInfo Type = iota
	// TypePadding is the type of a block that reserves space and has no content.
	TypePadding
	// TypeApplication is the type of a block that belongs to an application.
	TypeApplication
	// TypeSeekTable is the type of the block that holds the seek points.
	TypeSeekTable
	// TypeVorbisComment is the type of the block that holds the tags.
	TypeVorbisComment
	// TypeCueSheet is the type of a block that holds a cue sheet.
	TypeCueSheet
	// TypePicture is the type of a block that holds a picture.
	TypePicture
)

// typeForbidden is the block type that no block can have, since it looks like a frame's sync code.
const typeForbidden Type = 127

// Errors of the package.
var (
	// ErrNoMarker means that a reader does not hold a FLAC stream from its start.
	ErrNoMarker = errors.New("no FLAC stream marker")
	// ErrMalformed means that metadata does not fit the size of the block that holds it.
	ErrMalformed = errors.New("malformed metadata")
)

// contentTypes holds the types of the blocks that have content.
var contentTypes = []Type{
	TypeStreamInfo, TypeApplication, TypeSeekTable, TypeVorbisComment, TypeCueSheet, TypePicture,
}

// selectTypes returns the types that Read looks for.
//
// Parameters:
//   - types: the types asked for, or none for every type.
//
// Returns:
//   - map[Type]bool: whether to read the blocks of each type that has content.
func selectTypes(types []Type) map[Type]bool {
	wanted := make(map[Type]bool, len(contentTypes))

	for _, kind := range contentTypes {
		wanted[kind] = len(types) == 0 || slices.Contains(types, kind)
	}

	return wanted
}

// add parses the body of a block and adds its contents, or its type when they are malformed.
//
// Parameters:
//   - kind: the block's type.
//   - body: the block's body, which the contents may share.
//
// Returns:
//   - bool: whether another block of the type counts. It does not after a good block of a type that
//     a stream can hold only once.
func (b *Blocks) add(kind Type, body []byte) bool {
	var err error

	once := false

	switch kind {
	case TypeStreamInfo:
		once = true
		b.StreamInfo, err = ParseStreamInfo(body)
	case TypeApplication:
		b.Applications, err = appendParsed(b.Applications, body, ParseApplication)
	case TypeSeekTable:
		once = true
		b.SeekTable = ParseSeekTable(body)
	case TypeVorbisComment:
		once = true
		b.VorbisComment, err = ParseVorbisComment(body)
	case TypeCueSheet:
		b.CueSheets, err = appendParsed(b.CueSheets, body, ParseCueSheet)
	case TypePicture:
		b.Pictures, err = appendParsed(b.Pictures, body, ParsePicture)
	default:
	}

	if err != nil {
		b.Malformed = append(b.Malformed, kind)
	}

	return !once || err != nil
}

// appendParsed parses the body of a block and appends its contents to a list.
//
// Parameters:
//   - list: the contents of the blocks of the same type before it.
//   - body: the block's body.
//   - parse: parses a body of the block's type.
//
// Returns:
//   - []T: the list, unchanged when the body is malformed.
//   - error: the error of parse.
func appendParsed[T any](list []T, body []byte, parse func([]byte) (T, error)) ([]T, error) {
	parsed, err := parse(body)
	if err != nil {
		return list, err
	}

	return append(list, parsed), nil
}
