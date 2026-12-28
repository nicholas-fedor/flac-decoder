// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"errors"
	"io"

	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/source"
)

// Limits of the work on frames that fail. The unit is one byte read or one sample of one channel.
// Real damage stays far below them. Without them, a crafted stream could make the walker read the
// same bytes over and over.
const (
	// maxWaste is the work that costs nothing. It is enough for 2,000 stereo frames of 4,096 samples
	// in a row.
	maxWaste = 1 << 24
	// wastePerByte is the work that each byte passed over makes up for.
	wastePerByte = 8
)

// errDamaged means that the bytes after a header are not a whole frame.
var errDamaged = errors.New("damaged frame")

// charge counts the work on a frame that failed. When such frames have cost more than whole ones make up for, the
// search for the next frame leaves out some bytes in return.
//
// Parameters:
//   - header: the frame's header.
func (w *Walker) charge(header frame.Header) {
	// The reader goes on past the last byte when the stream ends inside the frame.
	read := min(w.reader.Offset(), len(w.Source.Bytes()))

	// The search goes on one byte later, so it reads these bytes again.
	w.Source.Work.AddBytes(read)

	w.waste += int64(header.BlockSize*header.Channels + read)

	skipped := min((w.waste-maxWaste)/wastePerByte, int64(len(w.Source.Bytes())-1))
	if skipped > 0 {
		w.Source.Pass(int(skipped))

		w.waste -= skipped * wastePerByte
	}
}

// decodeFrame decodes the frame that the unused bytes start with into the block.
//
// Parameters:
//   - header: the frame's header.
//
// Returns:
//   - error: [io.ErrUnexpectedEOF] when the stream ends inside the frame, an error for damage, or a
//     read error, after which the frame can be decoded again.
func (w *Walker) decodeFrame(header frame.Header) error {
	w.Source.Work.AddSamples(header.BlockSize * header.Channels)

	w.reader.Reset(w.Source.Bytes(), header.Size, w.Source)

	err := w.Block.Decode(&w.reader, header)
	if err == nil {
		size := int64(w.reader.Offset())

		w.largest = max(w.largest, size)

		// Work that gave samples makes up for work that gave none.
		w.waste = max(w.waste-size*wastePerByte-int64(header.BlockSize*header.Channels), 0)

		return nil
	}

	if errors.Is(err, source.ErrRead) {
		return err
	}

	// A frame of another format is none of the stream's. Before the first whole one, only STREAMINFO shows the format.
	fits := w.Fits(header)
	if w.Position.Starting() {
		fits = infoOf(header) == w.stated()
	}

	if fits {
		w.Position.Miss(header, w.Source.Place().Stream)
	}

	// This can leave out bytes of the frame, so it comes after the frame's place is noted.
	w.charge(header)

	// Damage can also lead the decoding of a whole frame past the end of the stream.
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return errDamaged
}
