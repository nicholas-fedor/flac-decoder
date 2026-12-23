// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

// ID3v2 tag headers.
const (
	// id3Magic starts an ID3v2 tag.
	id3Magic = "ID3"
	// id3HeaderSize is the size in bytes of a tag's header and of its optional footer.
	id3HeaderSize = 10
	// id3VersionAt is the offset of the major version.
	id3VersionAt = 3
	// id3RevisionAt is the offset of the revision.
	id3RevisionAt = 4
	// id3FlagsAt is the offset of the flags.
	id3FlagsAt = 5
	// id3SizeAt is the offset of the four-byte synchsafe size.
	id3SizeAt = 6
	// id3FooterFlag marks a tag with a footer.
	id3FooterFlag = 0x10
	// id3Invalid is the version or revision that no tag has.
	id3Invalid = 0xff
	// synchsafeBits is the number of bits each byte of a synchsafe integer holds.
	synchsafeBits = 7
	// synchsafeHigh is the bit that no byte of a synchsafe integer sets.
	synchsafeHigh = 0x80
)

// id3Rest returns how many bytes of an ID3v2 tag follow its header.
//
// Parameters:
//   - head: the tag's header.
//
// Returns:
//   - int64: the number of bytes, the footer included.
//   - bool: false when the header is invalid.
func id3Rest(head []byte) (int64, bool) {
	if head[id3VersionAt] == id3Invalid || head[id3RevisionAt] == id3Invalid {
		return 0, false
	}

	var size int64

	for _, digit := range head[id3SizeAt:id3HeaderSize] {
		if digit&synchsafeHigh != 0 {
			return 0, false
		}

		size = size<<synchsafeBits | int64(digit)
	}

	if head[id3FlagsAt]&id3FooterFlag != 0 {
		size += id3HeaderSize
	}

	return size, true
}
