// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"bytes"
	"errors"
	"io"
	"math"
)

// BrittleFile is a file that can start to fail.
type BrittleFile struct {
	*bytes.Reader

	// Reads is the number of reads until every one fails.
	Reads int
	// Seeks is the number of seeks until every one fails.
	Seeks int
}

// HiccupFile is a file that gives a few bytes at a time and fails to read once.
type HiccupFile struct {
	*bytes.Reader

	// Left is the number of reads up to the one that fails, or 0 when none does.
	Left int
	// Size is the most bytes that a read gives.
	Size int
}

// Steps is a reader that gives each of its steps in turn, and [io.EOF] after the last one.
type Steps []Step

// Step is what one read gives.
type Step struct {
	// Err is the error.
	Err error
	// Data holds the bytes, at most as many as the read has room for.
	Data []byte
}

// ReaderFunc is a function that reads.
type ReaderFunc func(buffer []byte) (int, error)

// Sizes of the decoder's reads, which tests build long streams around.
const (
	// ReadSize is the number of bytes that the decoder mostly asks a file for.
	ReadSize = 32 << 10
	// MaxFrameSize is the most bytes that the decoder keeps in search of the end of a frame.
	MaxFrameSize = 1<<24 - 1
)

// ErrBroken is what the readers here fail with.
var ErrBroken = errors.New("broken")

// Failures opens a file again and again. Each time, one more read works before every other one fails, and then one more
// seek.
//
// Parameters:
//   - data: the bytes of the file.
//   - open: opens the file, and returns its error.
//
// Returns:
//   - reads: the number of reads that open needs.
//   - seeks: the number of seeks that it needs.
//   - err: the first error that is not [ErrBroken].
//
//nolint:nonamedreturns // Same-type returns need names.
func Failures(data []byte, open func(file io.ReadSeeker) error) (reads, seeks int, err error) {
	for _, count := range []*int{&reads, &seeks} {
		for ; ; *count++ {
			file := NewBrittleFile(data)
			if count == &reads {
				file.Reads = reads
			} else {
				file.Seeks = seeks
			}

			err = open(file)
			if err == nil {
				break
			}

			if !errors.Is(err, ErrBroken) {
				return reads, seeks, err
			}
		}
	}

	return reads, seeks, nil
}

// NewBrittleFile returns a file that does not fail until it is told to.
//
// Parameters:
//   - data: the bytes of the file.
//
// Returns:
//   - *BrittleFile: the file.
func NewBrittleFile(data []byte) *BrittleFile {
	return &BrittleFile{Reader: bytes.NewReader(data), Reads: math.MaxInt, Seeks: math.MaxInt}
}

// Read reads, or fails.
//
// Parameters:
//   - buffer: where the bytes go.
//
// Returns:
//   - int: the number of bytes read.
//   - error: [ErrBroken] once no reads are left, or [io.EOF].
func (f *BrittleFile) Read(buffer []byte) (int, error) {
	f.Reads--
	if f.Reads < 0 {
		return 0, ErrBroken
	}

	return f.Reader.Read(buffer) //nolint:wrapcheck // A reader gives io.EOF as it is.
}

// Seek moves, or fails.
//
// Parameters:
//   - offset: how far to move.
//   - whence: from where.
//
// Returns:
//   - int64: the offset from the start.
//   - error: [ErrBroken] once no seeks are left, or an error of the move.
func (f *BrittleFile) Seek(offset int64, whence int) (int64, error) {
	f.Seeks--
	if f.Seeks < 0 {
		return 0, ErrBroken
	}

	return f.Reader.Seek(offset, whence) //nolint:wrapcheck // The error is that of the file.
}

// Read reads a few bytes, or fails.
//
// Parameters:
//   - buffer: where the bytes go.
//
// Returns:
//   - int: the number of bytes read.
//   - error: [ErrBroken] once, or [io.EOF].
func (f *HiccupFile) Read(buffer []byte) (int, error) {
	f.Left--
	if f.Left == 0 {
		return 0, ErrBroken
	}

	return f.Reader.Read(buffer[:min(len(buffer), f.Size)]) //nolint:wrapcheck // A reader gives io.EOF as it is.
}

// Read gives the next step.
//
// Parameters:
//   - buffer: where the bytes go.
//
// Returns:
//   - int: the number of bytes read.
//   - error: the error of the step, or [io.EOF] when no step is left.
func (s *Steps) Read(buffer []byte) (int, error) {
	if len(*s) == 0 {
		return 0, io.EOF
	}

	next := (*s)[0]

	*s = (*s)[1:]

	return copy(buffer, next.Data), next.Err
}

// Read calls the function.
//
// Parameters:
//   - buffer: where the bytes go.
//
// Returns:
//   - int: the number of bytes that the function gives.
//   - error: the error that it gives.
func (f ReaderFunc) Read(buffer []byte) (int, error) {
	return f(buffer)
}
