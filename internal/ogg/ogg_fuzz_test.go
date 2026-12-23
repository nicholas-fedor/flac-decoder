// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
)

// FuzzReader checks that any file gives bytes of the file in their order up to its end, the same ones when it comes
// one byte at a time, and that a move gives none from before it.
//
// The seed corpus holds a file with two streams, junk and damage, and one with three links.
func FuzzReader(f *testing.F) {
	link, chain := linkFile(), chainFile()

	f.Add(link.data[:link.starts[len(link.starts)-2]], uint16(100))
	f.Add(chain.data, uint16(200))

	f.Fuzz(func(t *testing.T, data []byte, place uint16) {
		file := bytes.NewReader(data)
		reader := startReader(file)

		offsets := collect(t, data, reader.all)
		assert.True(t, slices.IsSortedFunc(offsets, func(after, before int64) int { return int(after - before - 1) }))

		assert.Equal(t, offsets, collect(t, data, startReader(iotest.OneByteReader(bytes.NewReader(data))).all))

		move(t, reader, file, int64(place))

		rest := collect(t, data, reader.all)
		if len(rest) > 0 {
			assert.GreaterOrEqual(t, rest[0], int64(place))
		}
	})
}
