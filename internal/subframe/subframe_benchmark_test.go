// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"math/rand/v2"
	"testing"

	"github.com/nicholas-fedor/flac-decoder/internal/bits"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// BenchmarkDecode measures decoding a subframe of 4,096 samples of 16 bits, for each type and for low
// and high orders of prediction.
func BenchmarkDecode(b *testing.B) {
	const size = 4096

	// kind is the type of the subframe.
	tests := []struct {
		name string
		kind int
	}{
		{"constant", flactest.Constant},
		{"verbatim", flactest.Verbatim},
		{"fixed-2", flactest.Fixed + 2},
		{"fixed-4", flactest.Fixed + 4},
		{"linear-8", flactest.Linear + 8},
		{"linear-12", flactest.Linear + 12},
		{"linear-32", flactest.Linear + 32},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			random := rand.New(rand.NewPCG(1, 0))

			built := flactest.Subframe{
				Samples: make([]int64, size), Coefficients: nil,
				Partitions: []flactest.Partition{{Parameter: 8, Escaped: flactest.Unescaped}},
				Type:       tt.kind, BitDepth: 16, Wasted: 0, Precision: 14, Shift: 13,
			}

			if tt.kind != flactest.Constant {
				for at := range built.Samples {
					built.Samples[at] = random.Int64N(256) - 128
				}
			}

			// The prediction is the average of the newest and the oldest sample that it can use.
			if order := tt.kind - flactest.Linear; order > 0 {
				built.Coefficients = make([]int64, order)
				built.Coefficients[0] = 1 << built.Shift / 2
				built.Coefficients[order-1] = 1 << built.Shift / 2
			}

			data := flactest.Audio(built)
			reader := new(bits.Reader)
			samples := make([]int64, size)

			for b.Loop() {
				reader.Reset(data, 0, nil)

				err := Decode(samples, reader, built.BitDepth)
				if err != nil {
					b.Fatal(err)
				}
			}

			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/size, "ns/sample")
		})
	}
}
