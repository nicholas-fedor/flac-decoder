// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package frame

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// noise returns 64 KiB of random bytes that are the same in every run.
func noise() []byte {
	out := make([]byte, 64<<10)
	rand.NewChaCha8([32]byte{}).Read(out)

	return out
}

// BenchmarkParse measures parsing one header.
func BenchmarkParse(b *testing.B) {
	head := cdHead.Bytes()

	for b.Loop() {
		if _, err := Parse(head); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCheckCRC measures checking a frame of 9 KB, the usual size at 16 bits and 44.1 kHz.
func BenchmarkCheckCRC(b *testing.B) {
	whole := cdHead.Frame(noise()[:9<<10])

	b.SetBytes(int64(len(whole)))

	for b.Loop() {
		if !CheckCRC(whole) {
			b.Fatal("the CRC-16 does not match")
		}
	}
}

// BenchmarkFind measures a search through random bytes to the header after them.
func BenchmarkFind(b *testing.B) {
	window := slices.Concat(noise(), cdHead.Bytes())

	b.SetBytes(int64(len(window)))

	for b.Loop() {
		if _, _, found := Find(window, nil); !found {
			b.Fatal("no header found")
		}
	}
}

// BenchmarkSize measures finding the end of a frame of random bytes.
func BenchmarkSize(b *testing.B) {
	window := slices.Concat(cdHead.Frame(noise()), cdHead.Bytes())

	b.SetBytes(int64(len(window)))

	for b.Loop() {
		if _, ok := Size(window); !ok {
			b.Fatal("no end found")
		}
	}
}
