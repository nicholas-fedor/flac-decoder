// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"cmp"
	"slices"
)

// span is a range of numbers that damaged frames cover without a hole.
type span struct {
	// from is the first number.
	from int64
	// to is the number after the last one.
	to int64
}

// spans is ranges of numbers in order, with a hole between any two of them. A change makes a new slice, since copies of
// a [Position] share it.
type spans []span

// maxSpans is the most spans in one slice. Every one that a crafted file adds takes memory until the gap ends.
const maxSpans = 256

// between returns how many numbers the spans cover from one number up to another one.
//
// Parameters:
//   - from: the first number.
//   - end: the number after the last one.
//
// Returns:
//   - int64: how many.
func (s spans) between(from, end int64) int64 {
	var covered int64

	for _, part := range s {
		covered += max(min(part.to, end)-max(part.from, from), 0)
	}

	return covered
}

// with returns the spans with one more frame. They stay the same when it needs a span beyond the most that there can
// be.
//
// Parameters:
//   - number: the first number that the frame covers.
//   - size: how many it covers.
//
// Returns:
//   - spans: the new ones.
func (s spans) with(number, size int64) spans {
	added := span{from: number, to: number + size}

	low, _ := slices.BinarySearchFunc(s, number, func(earlier span, number int64) int {
		return cmp.Compare(earlier.to, number)
	})

	high := low
	for high < len(s) && s[high].from <= added.to {
		high++
	}

	if low == high && len(s) == maxSpans {
		return s
	}

	for _, touched := range s[low:high] {
		added.from, added.to = min(added.from, touched.from), max(added.to, touched.to)
	}

	return slices.Concat(s[:low], spans{added}, s[high:])
}
