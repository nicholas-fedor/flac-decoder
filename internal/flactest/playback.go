// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"io"
	"slices"
)

// ReadAll reads samples until an error.
//
// Parameters:
//   - read: reads samples like the Read method of a decoder.
//   - size: the most samples to ask for at a time.
//
// Returns:
//   - []int32: the samples.
//   - error: the error, or [io.ErrNoProgress] when a read gives neither a sample nor an error.
func ReadAll(read func(dst []int32) (int, error), size int) ([]int32, error) {
	var samples []int32

	for buffer := slices.Grow([]int32(nil), size)[:size]; ; {
		count, err := read(buffer)

		samples = append(samples, buffer[:count]...)

		if err != nil {
			return samples, err
		}

		if count == 0 {
			return samples, io.ErrNoProgress
		}
	}
}

// ReadGroups reads one sample of every channel at a time.
//
// Parameters:
//   - read: reads samples like the Read method of a decoder.
//   - next: returns the index of the sample that comes next.
//   - channels: the number of channels.
//   - limit: the most groups to read.
//
// Returns:
//   - []int64: the index of each group.
//   - []int32: the samples of the groups.
//   - error: the error that ended the reads before the limit.
func ReadGroups(read func(dst []int32) (int, error), next func() int64, channels, limit int) ([]int64, []int32, error) {
	var (
		indexes []int64
		samples []int32
	)

	for group := slices.Grow([]int32(nil), channels)[:channels]; len(indexes) < limit; {
		_, err := read(group)
		if err != nil {
			return indexes, samples, err
		}

		// Only the frame after a long gap shows how far the index moves.
		indexes, samples = append(indexes, next()-1), append(samples, group...)
	}

	return indexes, samples, nil
}
