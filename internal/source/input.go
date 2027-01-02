// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"context"
	"errors"
	"io"
)

// input is a stream that gives no more bytes once the current search has ended.
//
// A search can read for long before it gets a turn. Metadata can go on for ever, and so can the pages of other streams.
type input struct {
	// reader is the stream.
	reader io.Reader
	// ctx is the context of the current search.
	ctx context.Context //nolint:containedctx // The readers of metadata, frames and pages pass none on.
	// file moves the stream, or is nil for a stream that cannot seek.
	file io.Seeker
	// offset is where in the file the next read starts.
	offset int64
	// size is the size of the file in bytes, or 0 for a stream that cannot seek. It is what the file says until a read
	// meets the end before that. An [io.SectionReader] over a file of unknown size can say the highest number there is.
	size int64
}

// Read reads the next bytes.
//
// Parameters:
//   - dst: where the bytes go.
//
// Returns:
//   - int: the number of bytes.
//   - error: the context's error, or an error of the stream.
func (i *input) Read(dst []byte) (int, error) {
	err := i.ctx.Err()
	if err != nil {
		return 0, err //nolint:wrapcheck // The source wraps it.
	}

	read, err := i.reader.Read(dst)

	i.offset += int64(read)

	if errors.Is(err, io.EOF) {
		i.size = min(i.size, i.offset)
	}

	return read, err //nolint:wrapcheck // The source wraps it.
}

// moveTo moves the file to where the next read starts.
//
// Parameters:
//   - offset: the offset in the file.
//
// Returns:
//   - error: an error of the move.
func (i *input) moveTo(offset int64) error {
	_, err := i.file.Seek(offset, io.SeekStart)
	if err == nil {
		i.offset = offset
	}

	return err //nolint:wrapcheck // The source wraps it.
}
