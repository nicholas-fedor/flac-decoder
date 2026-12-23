// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac_test

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nicholas-fedor/flac-decoder"
)

// BenchmarkRead measures decoding whole files, and how many times faster than real time that is.
func BenchmarkRead(b *testing.B) {
	for _, name := range slices.Sorted(maps.Keys(fixtures)) {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				b.Fatal(err)
			}

			var played time.Duration

			for b.Loop() {
				decoder, err := flac.OpenStream(b.Context(), bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}

				info := decoder.Info()
				buffer := make([]int32, 4096*info.Channels)

				for err == nil {
					var read int

					read, err = decoder.Read(buffer)
					played += time.Duration(read/info.Channels) * time.Second / time.Duration(info.SampleRate)
				}

				if !errors.Is(err, io.EOF) {
					b.Fatal(err)
				}
			}

			b.ReportMetric(played.Seconds()/b.Elapsed().Seconds(), "x_realtime")
		})
	}
}
