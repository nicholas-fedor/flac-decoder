// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package subframe

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// predictPlainly turns a residual into samples one product at a time.
func predictPlainly(samples, coefficients []int64, shift int) {
	for at := len(coefficients); at < len(samples); at++ {
		var sum int64

		for index, coefficient := range coefficients {
			sum += coefficient * samples[at-len(coefficients)+index]
		}

		samples[at] += sum >> shift
	}
}

// randomNumbers returns numbers that use every bit, so that sums of them wrap around as they can in a
// damaged frame.
func randomNumbers(random *rand.Rand, count int) []int64 {
	numbers := make([]int64, count)
	for at := range numbers {
		numbers[at] = int64(random.Uint64())
	}

	return numbers
}

// TestPredict checks every order against the plain loop. The sizes lie around the 33rd sample, where
// the products start to come from fixed places.
func TestPredict(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 0))

	for order := range maxOrder + 1 {
		coefficients := randomNumbers(random, order)

		for _, size := range []int{order, order + 1, maxOrder, maxOrder + 1, maxOrder + 2, 200} {
			samples := randomNumbers(random, size)
			shift := random.IntN(maxShift + 1)

			want := slices.Clone(samples)
			predictPlainly(want, coefficients, shift)

			predict(samples, coefficients, shift)
			require.Equal(t, want, samples, "order %d, %d samples", order, size)
		}
	}
}

// TestAccumulate checks that the running sums of each fixed order give what its coefficients give.
func TestAccumulate(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(2, 0))

	for order, coefficients := range [][]int64{{}, {1}, {-1, 2}, {1, -3, 3}, {-1, 4, -6, 4}} {
		for _, size := range []int{order + 1, order + 2, 100} {
			samples := randomNumbers(random, size)

			want := slices.Clone(samples)
			predictPlainly(want, coefficients, 0)

			accumulate(samples, order)
			require.Equal(t, want, samples, "order %d, %d samples", order, size)
		}
	}
}
