// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"slices"

	"github.com/nicholas-fedor/flac-decoder/internal/timeline"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// run is a row of bytes that lie next to each other in the file.
type run struct {
	// start is the offset in the file of the first byte.
	start int64
	// end is the offset in the file after the last byte.
	end int64
}

// Mark is a point in the work of a source that [Source.Return] goes back to.
type Mark struct {
	// place is where the last used byte ends.
	place timeline.Place
	// declared is the STREAMINFO that a search has gone past since the last used frame, or the zero StreamInfo.
	declared metadata.StreamInfo
	// trust tells what the next marker is.
	trust trust
}

// places tells where in the file the unused bytes of a stream are. Those of a native stream are one run. Between
// those of an Ogg stream lie the headers of its pages and the pages of other streams.
type places struct {
	// runs holds the runs of bytes in the order of the file.
	runs []run
	// used is the number of runs at the start of the list whose bytes are all used.
	used int
}

// maxRuns is the most runs of unused bytes. The largest frame has fewer in any real file. Without a limit, a crafted
// file with a byte in each page would take up 16 times as much memory for the runs as for the bytes.
const maxRuns = 1 << 16

// add adds bytes after the unused ones.
//
// Parameters:
//   - offset: the offset in the file of the first byte.
//   - size: the number of bytes.
func (p *places) add(offset int64, size int) {
	end := offset + int64(size)

	last := len(p.runs) - 1
	if last >= p.used && p.runs[last].end == offset {
		p.runs[last].end = end

		return
	}

	// Moving only as many runs as were used keeps the cost of a stream with tiny pages in proportion.
	if p.used > len(p.runs)/2 {
		p.runs, p.used = slices.Delete(p.runs, 0, p.used), 0
	}

	p.runs = append(p.runs, run{start: offset, end: end})
}

// after returns where some of the next bytes end. It uses none of them.
//
// Parameters:
//   - count: the number of bytes, at least one and at most as many as there are.
//
// Returns:
//   - int64: the offset in the file after the last of them.
func (p *places) after(count int) int64 {
	left := int64(count)

	for _, next := range p.runs[p.used:] {
		size := next.end - next.start
		if left <= size {
			return next.start + left
		}

		left -= size
	}

	return 0
}

// at returns the offset in the file of an unused byte.
//
// A search asks for a byte near the end after each read. Counting from there keeps the cost of a stream with tiny pages
// in proportion.
//
// Parameters:
//   - rest: the number of unused bytes from that one on, at most as many as there are.
//
// Returns:
//   - int64: the offset. With no byte left, it is where the last one ends.
func (p *places) at(rest int) int64 {
	left := int64(rest)

	for _, last := range slices.Backward(p.runs[p.used:]) {
		size := last.end - last.start
		if left <= size {
			return last.end - left
		}

		left -= size
	}

	return 0
}

// before returns how many of the unused bytes come before an offset in the file.
//
// Parameters:
//   - offset: the offset.
//
// Returns:
//   - int64: the number of bytes.
//   - bool: whether the unused bytes reach the offset. It is then at one of them, between two of them or right
//     after the last one.
func (p *places) before(offset int64) (int64, bool) {
	count := int64(0)

	for at, next := range p.runs[p.used:] {
		if at == 0 && offset < next.start {
			return 0, false
		}

		if offset < next.end {
			return count + max(offset-next.start, 0), true
		}

		count += next.end - next.start
	}

	return count, count > 0 && offset == p.runs[len(p.runs)-1].end
}

// clear forgets all bytes.
func (p *places) clear() {
	p.runs, p.used = p.runs[:0], 0
}

// full reports whether the unused bytes are in as many runs as there can be.
//
// Returns:
//   - bool: whether they are.
func (p *places) full() bool {
	return len(p.runs)-p.used >= maxRuns
}

// pass uses the next bytes.
//
// Parameters:
//   - count: the number of bytes, at least one and at most as many as there are.
//
// Returns:
//   - end: the offset in the file after the last of them.
//   - next: the offset of the first byte after them, or end when there is none.
//
//nolint:nonamedreturns // Same-type returns need names.
func (p *places) pass(count int) (end, next int64) {
	first := &p.runs[p.used]

	end = first.start + int64(count)

	for end > first.end {
		// The rest of the bytes are in the runs after this one.
		rest := end - first.end

		p.used++

		first = &p.runs[p.used]
		end = first.start + rest
	}

	first.start = end

	if end < first.end {
		return end, end
	}

	p.used++

	if p.used == len(p.runs) {
		return end, end
	}

	return end, p.runs[p.used].start
}
