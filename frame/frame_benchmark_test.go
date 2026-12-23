// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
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
