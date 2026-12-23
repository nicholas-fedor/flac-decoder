// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import "io"

// Source gives the bytes of a frame a few at a time.
type Source struct {
	// Data holds every byte of the frame.
	Data []byte
	// Size is the number of bytes to add at a time.
	Size int
	// given is the number of bytes given.
	given int
}

// More adds bytes to those given.
//
// Returns:
//   - []byte: every byte given, from the start of the frame.
//   - error: [io.EOF] when all of them were given before.
func (s *Source) More() ([]byte, error) {
	if s.given == len(s.Data) {
		return nil, io.EOF
	}

	s.given = min(s.given+s.Size, len(s.Data))

	return s.Data[:s.given], nil
}
