// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFiles checks that every file is listed once with checksums of the right form, how many each group has, and how
// many files are valid.
func TestFiles(t *testing.T) {
	t.Parallel()

	sha256Form, md5Form := regexp.MustCompile("^[0-9a-f]{64}$"), regexp.MustCompile("^[0-9a-f]{32}$")
	groups, valid := map[string]int{}, map[bool]int{}
	sums := map[string]bool{}

	for _, file := range Files {
		groups[file.Group]++
		valid[file.Valid()]++
		sums[file.SHA256] = true

		assert.Regexp(t, sha256Form, file.SHA256, file.Name)

		for _, audio := range file.Audio {
			assert.Regexp(t, md5Form, audio, file.Name)
		}
	}

	assert.Equal(t, map[string]int{"subset": 64, "uncommon": 11, "faulty": 11}, groups)
	assert.Equal(t, map[bool]int{true: 75, false: 11}, valid)
	assert.Len(t, sums, 86)
}

// TestPath checks where a cache holds a file.
func TestPath(t *testing.T) {
	t.Parallel()

	file := File{Group: "subset", Name: "01 - blocksize 4096.flac", SHA256: "", Audio: nil}

	assert.Equal(t, filepath.Join("cache", "subset", "01 - blocksize 4096.flac"), file.Path("cache"))
}
