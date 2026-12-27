// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBrittleFile checks that reads and seeks each work as often as they are set to, and fail from then on.
func TestBrittleFile(t *testing.T) {
	t.Parallel()

	file := &BrittleFile{Reader: bytes.NewReader([]byte("abc")), Reads: 1, Seeks: 1}
	buffer := make([]byte, 2)

	read, err := file.Read(buffer)
	require.NoError(t, err)
	assert.Equal(t, "ab", string(buffer[:read]))

	offset, err := file.Seek(1, io.SeekStart)
	require.NoError(t, err)
	assert.Equal(t, int64(1), offset)

	for range 2 {
		_, err = file.Read(buffer)
		require.ErrorIs(t, err, ErrBroken)

		_, err = file.Seek(0, io.SeekStart)
		require.ErrorIs(t, err, ErrBroken)
	}
}

// TestHiccupFile checks that one read fails and loses no bytes, and that none does when the number of reads is 0.
func TestHiccupFile(t *testing.T) {
	t.Parallel()

	for left, want := range map[int][]string{0: {"ab", "cd", "e"}, 2: {"ab", "", "cd", "e"}} {
		file := &HiccupFile{Reader: bytes.NewReader([]byte("abcde")), Left: left, Size: 2}
		buffer := make([]byte, 5)

		for at, bytesRead := range want {
			read, err := file.Read(buffer)

			assert.Equal(t, bytesRead, string(buffer[:read]))
			assert.Equal(t, at+1 == left, err != nil, "read %d of %v", at, want)
		}

		_, err := file.Read(buffer)
		require.Equal(t, io.EOF, err)
	}
}

// TestSteps checks that each read gives the bytes and the error of its step, and that the end stays the end.
func TestSteps(t *testing.T) {
	t.Parallel()

	steps := &Steps{{Err: nil, Data: []byte("ab")}, {Err: ErrBroken, Data: []byte("c")}}
	buffer := make([]byte, 3)

	read, err := steps.Read(buffer)
	require.NoError(t, err)
	assert.Equal(t, "ab", string(buffer[:read]))

	read, err = steps.Read(buffer)
	require.ErrorIs(t, err, ErrBroken)
	assert.Equal(t, "c", string(buffer[:read]))

	for range 2 {
		_, err = steps.Read(buffer)
		require.Equal(t, io.EOF, err)
	}
}

// TestReaderFunc checks that a read calls the function.
func TestReaderFunc(t *testing.T) {
	t.Parallel()

	read, err := ReaderFunc(func(buffer []byte) (int, error) { return len(buffer), io.EOF }).Read(make([]byte, 3))
	require.Equal(t, io.EOF, err)
	assert.Equal(t, 3, read)
}
