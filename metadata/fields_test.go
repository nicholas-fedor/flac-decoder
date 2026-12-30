// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFields reads one field of each type from a body that holds just those.
func TestFields(t *testing.T) {
	t.Parallel()

	data := fields{rest: []byte{1, 0, 0, 0, 2, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 'a', 'b'}}

	assert.Equal(t, uint8(1), data.uint8())
	assert.Equal(t, uint32(2), data.uint32())
	assert.Equal(t, uint32(3), data.littleUint32())
	assert.Equal(t, int64(4), data.samples())
	assert.Equal(t, []byte("ab"), data.bytes(2))
	assert.Empty(t, data.bytes(0))
	assert.False(t, data.malformed)
}

// TestFieldsMalformed checks that a field the body ends before reads as zero, and so does every
// field after it, even one that would fit.
func TestFieldsMalformed(t *testing.T) {
	t.Parallel()

	// Each case reads a field that takes more than three bytes.
	for name, read := range map[string]func(*fields){
		"bytes":         func(data *fields) { assert.Nil(t, data.bytes(4)) },
		"largest size":  func(data *fields) { assert.Nil(t, data.bytes(1<<32-1)) },
		"32 bits":       func(data *fields) { assert.Zero(t, data.uint32()) },
		"little endian": func(data *fields) { assert.Zero(t, data.littleUint32()) },
		"samples":       func(data *fields) { assert.Zero(t, data.samples()) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := fields{rest: []byte{1, 2, 3}}
			read(&data)

			assert.True(t, data.malformed)
			assert.Zero(t, data.uint8())
			assert.Nil(t, data.bytes(1))
		})
	}
}

// TestFieldsSamplesRange checks the largest number of samples and the one above it.
func TestFieldsSamplesRange(t *testing.T) {
	t.Parallel()

	largest := fields{rest: []byte{0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}
	assert.Equal(t, int64(1<<63-1), largest.samples())
	assert.False(t, largest.malformed)

	above := fields{rest: []byte{0x80, 0, 0, 0, 0, 0, 0, 0}}
	assert.Zero(t, above.samples())
	assert.True(t, above.malformed)
}
