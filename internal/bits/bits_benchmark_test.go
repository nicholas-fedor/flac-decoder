// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package bits

import (
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
)

// BenchmarkRice measures reading 4,096 Rice codes whose numbers suit their parameter. A 16-bit stream
// mostly has parameters up to 8, and a 24-bit one has parameters around 15.
func BenchmarkRice(b *testing.B) {
	const count = 4096

	for _, parameter := range []int{2, 8, 15} {
		b.Run(strconv.Itoa(parameter), func(b *testing.B) {
			random := rand.New(rand.NewPCG(1, 0))
			numbers := make([]int64, count)

			var data flactest.Bits

			for range count {
				data.Rice(int64(random.NormFloat64()*float64(int(1)<<parameter)/2), parameter)
			}

			// The window goes on after the codes, as it does before the end of a stream.
			data.Unsigned(0, 64)

			reader := new(Reader)

			for b.Loop() {
				reader.Reset(data.Bytes(), 0, nil)
				reader.Rice(numbers, parameter)
			}

			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/count, "ns/code")
		})
	}
}
