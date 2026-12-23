// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"encoding/binary"
	"slices"
)

// VorbisComment holds the raw field values of a Vorbis comment block.
type VorbisComment struct {
	// Vendor is the vendor string.
	Vendor string
	// Fields holds the fields, each a name and a value joined by an equals sign.
	Fields []string
}

// Picture holds the raw field values of a picture block.
type Picture struct {
	// MediaType is the media type.
	MediaType string
	// Description is the description.
	Description string
	// Data is the picture data.
	Data []byte
	// Type is the picture type.
	Type uint32
	// Width is the width in pixels.
	Width uint32
	// Height is the height in pixels.
	Height uint32
	// Depth is the color depth.
	Depth uint32
	// Colors is the number of colors.
	Colors uint32
}

// Bytes encodes the body of the block.
//
// Returns:
//   - []byte: the body.
func (c VorbisComment) Bytes() []byte {
	out := slices.Concat(little(len(c.Vendor)), []byte(c.Vendor), little(len(c.Fields)))

	for _, field := range c.Fields {
		out = slices.Concat(out, little(len(field)), []byte(field))
	}

	return out
}

// Bytes encodes the body of the block.
//
// Returns:
//   - []byte: the body.
func (p Picture) Bytes() []byte {
	out := binary.BigEndian.AppendUint32(nil, p.Type)

	for _, text := range []string{p.MediaType, p.Description} {
		out = append(append(out, big(len(text))...), text...)
	}

	for _, value := range []uint32{p.Width, p.Height, p.Depth, p.Colors} {
		out = binary.BigEndian.AppendUint32(out, value)
	}

	return slices.Concat(out, big(len(p.Data)), p.Data)
}

// little encodes a size in 32 bits, least significant byte first.
//
// Parameters:
//   - size: the size.
//
// Returns:
//   - []byte: the encoded size.
func little(size int) []byte {
	return binary.LittleEndian.AppendUint32(nil, uint32(size)) //nolint:gosec // A test's sizes are small.
}

// big encodes a size in 32 bits, most significant byte first.
//
// Parameters:
//   - size: the size.
//
// Returns:
//   - []byte: the encoded size.
func big(size int) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(size)) //nolint:gosec // A test's sizes are small.
}
