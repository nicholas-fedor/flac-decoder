// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"bytes"
	"errors"
)

// Find finds the first frame header in window.
//
// The search stops at a header that the window ends before completing, since a longer window may
// complete it. When the stream ends with the window, a search from the byte after that offset covers
// the rest.
//
// Parameters:
//   - window: the bytes to search.
//   - accept: reports whether a header may be the one, or nil to take any header.
//
// Returns:
//   - int: the offset of the header, or else the offset where a search of a longer window starts
//     again.
//   - Header: the header, or the zero Header when there is none.
//   - bool: whether a header was found.
func Find(window []byte, accept func(Header) bool) (int, Header, bool) {
	var none Header

	for at := 0; ; at++ {
		skipped := bytes.IndexByte(window[at:], syncFirst)
		if skipped < 0 {
			return len(window), none, false
		}

		at += skipped

		// A picture can hold long runs of 0xff. The byte after each one tells more cheaply than a parse that no
		// header starts there.
		if at+1 < len(window) && !validCodes(1, window[at+1]) {
			continue
		}

		head, err := Parse(window[at:])
		if errors.Is(err, ErrShortHeader) {
			return at, none, false
		}

		if err == nil && (accept == nil || accept(head)) {
			return at, head, true
		}
	}
}

// Size finds the size of the frame at the start of window.
//
// The frame ends where its CRC-16 matches and another frame's header starts. The last frame of a
// stream has no header after it, so Size does not find its end. [CheckCRC] tells whether the bytes
// left in a stream are one whole frame.
//
// Parameters:
//   - window: the bytes from the frame's header onward.
//
// Returns:
//   - int: the size in bytes, header and CRC-16 included.
//   - bool: false when window does not start with a header, when it ends before the header of the
//     next frame does, or when the frame is damaged.
func Size(window []byte) (int, bool) {
	head, err := Parse(window)
	if err != nil {
		return 0, false
	}

	var crc uint16

	size := 0

	for end := head.Size + crc16Size; end < len(window); end++ {
		skipped, _, found := Find(window[end:], nil)
		if !found {
			return 0, false
		}

		end += skipped

		crc = updateCRC16(crc, window[size:end])
		size = end

		if crc == 0 {
			return size, true
		}
	}

	return 0, false
}
