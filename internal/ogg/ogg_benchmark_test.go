// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package ogg

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// BenchmarkReader measures reading the pages of a stream. Encoders write pages of about 4 KiB or full ones.
func BenchmarkReader(b *testing.B) {
	const audio = 1 << 20

	// size is the number of bytes in the body of a page.
	tests := []struct {
		name string
		size int
	}{{"4K", 4096}, {"64K", maxSegments * maxSegments}}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			page := flactest.OggPacket(flacSerial, 0, "\xff\xf8"+strings.Repeat("f", tt.size-2))
			data := slices.Concat(flactest.OggPacket(flacSerial, flagFirst, first), bytes.Repeat(page, audio/tt.size))

			b.SetBytes(int64(len(data)))

			for b.Loop() {
				reader := startReader(bytes.NewReader(data))

				var err error
				for err == nil {
					_, err = reader.all()
				}

				if !errors.Is(err, io.EOF) {
					b.Fatal(err)
				}
			}
		})
	}
}
