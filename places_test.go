// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestPlaces compares the places with a list that has the offset of every byte, over a random order of calls.
func TestPlaces(t *testing.T) {
	t.Parallel()

	var (
		tested places
		unused []int64
		last   int64
	)

	random := rand.New(rand.NewPCG(1, 0))

	for range 20000 {
		switch random.IntN(5) {
		case 0, 1:
			offset, size := last+random.Int64N(3)*30, 1+random.IntN(300)
			tested.add(offset, size)

			for last = offset; last < offset+int64(size); last++ {
				unused = append(unused, last)
			}
		case 2:
			if len(unused) == 0 {
				continue
			}

			count := 1 + random.IntN(len(unused))
			end, next := tested.pass(count)
			want := unused[count-1] + 1

			assert.Equal(t, want, end)

			unused = unused[count:]
			if len(unused) > 0 {
				want = unused[0]
			}

			assert.Equal(t, want, next)

			// The bytes that a caller puts back were used last.
			size := random.IntN(4)
			if size == 0 {
				continue
			}

			tested.putBack(end, size)

			for range size {
				want--
				unused = slices.Insert(unused, 0, want)
			}
		case 3:
			offset := max(last-random.Int64N(2000), 0) + 5
			count, reached := tested.before(offset)
			want, _ := slices.BinarySearch(unused, offset)
			known := len(unused) > 0 && offset >= unused[0] && offset <= last

			assert.Equal(t, known, reached)

			if known {
				assert.Equal(t, int64(want), count)
			}
		default:
			if random.IntN(50) == 0 {
				tested.clear()

				unused = nil
			}
		}
	}

	assert.Less(t, len(tested.runs), 20000/4)
}
