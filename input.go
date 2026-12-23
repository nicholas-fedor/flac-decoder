// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"context"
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

	return i.reader.Read(dst) //nolint:wrapcheck // The source wraps it.
}
