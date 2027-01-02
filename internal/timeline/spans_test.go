// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSpans checks that the spans cover each number once, whatever the order of the frames is. A plain set of numbers
// says which ones they are.
func TestSpans(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 2))

	for range 200 {
		var seen spans

		plain := map[int64]bool{}

		for range 60 {
			number, size := random.Int64N(400), 1+random.Int64N(12)
			seen = seen.with(number, size)

			for at := number; at < number+size; at++ {
				plain[at] = true
			}
		}

		from := random.Int64N(200)
		end := from + random.Int64N(200)

		var want int64

		for number := from; number < end; number++ {
			if plain[number] {
				want++
			}
		}

		assert.Equal(t, want, seen.between(from, end))

		for at := 1; at < len(seen); at++ {
			assert.Less(t, seen[at-1].to, seen[at].from)
		}
	}
}

// TestSpansMost checks that the number of spans has a limit, and that frames next to them still count after it.
func TestSpansMost(t *testing.T) {
	t.Parallel()

	var seen spans

	for number := range int64(1000) {
		seen = seen.with(2*number, 1)
	}

	assert.Len(t, seen, 256)

	assert.EqualValues(t, 257, seen.with(1, 1).between(0, 2000))
}
