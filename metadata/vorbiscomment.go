// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"fmt"
	"strings"
)

// VorbisComment holds the tags of a stream.
type VorbisComment struct {
	// Vendor names the program that wrote the stream.
	Vendor string
	// Fields holds the fields in the order of the stream.
	Fields []Field
}

// Field is one tag.
//
// Its strings hold the bytes of the stream, which are not always the UTF-8 they should be.
type Field struct {
	// Name is the name, in the case the stream has it in.
	Name string
	// Value is the value.
	Value string
}

// maxFields is the most fields read from a Vorbis comment.
//
// A block of 16 MiB can hold millions, which no real file does.
const maxFields = 100_000

// ParseVorbisComment parses the body of a Vorbis comment block.
//
// It keeps what it can read of a damaged block. A field without an equals sign is left out. When the
// size of a field is wrong, the fields before it are kept. Only the first 100,000 fields are kept.
//
// Parameters:
//   - body: the block's body, or the same structure in another container.
//
// Returns:
//   - VorbisComment: the vendor and the fields.
//   - error: [ErrMalformed] when body ends before the vendor does.
func ParseVorbisComment(body []byte) (VorbisComment, error) {
	var comment VorbisComment

	data := fields{rest: body, malformed: false}
	vendor := data.bytes(data.littleUint32())

	if data.malformed {
		return comment, fmt.Errorf("parse Vorbis comment block of %d bytes: %w", len(body), ErrMalformed)
	}

	comment.Vendor = string(vendor)

	for range data.littleUint32() {
		field := data.bytes(data.littleUint32())
		if data.malformed || len(comment.Fields) == maxFields {
			break
		}

		name, value, found := strings.Cut(string(field), "=")
		if found {
			comment.Fields = append(comment.Fields, Field{Name: name, Value: value})
		}
	}

	return comment, nil
}

// Get returns the first value of a field.
//
// Parameters:
//   - name: the field's name, in any case.
//
// Returns:
//   - string: the value, or an empty string when there is no such field.
func (c VorbisComment) Get(name string) string {
	for _, field := range c.Fields {
		if field.named(name) {
			return field.Value
		}
	}

	return ""
}

// Values returns every value of a field.
//
// Parameters:
//   - name: the field's name, in any case.
//
// Returns:
//   - []string: the values in the order of the stream, or nil when there is no such field.
func (c VorbisComment) Values(name string) []string {
	var values []string

	for _, field := range c.Fields {
		if field.named(name) {
			values = append(values, field.Value)
		}
	}

	return values
}

// named reports whether the field has a name.
//
// Only the letters A to Z match in another case. Every other byte must be the same, since a name can
// hold bytes that are not UTF-8.
//
// Parameters:
//   - name: the name.
//
// Returns:
//   - bool: whether the names match.
func (f Field) named(name string) bool {
	if len(f.Name) != len(name) {
		return false
	}

	for at := range len(name) {
		if lower(f.Name[at]) != lower(name[at]) {
			return false
		}
	}

	return true
}

// lower returns the lower case of a letter from A to Z, and any other byte as it is.
//
// Parameters:
//   - char: the byte.
//
// Returns:
//   - byte: the byte in lower case.
func lower(char byte) byte {
	if char >= 'A' && char <= 'Z' {
		return char - 'A' + 'a'
	}

	return char
}
