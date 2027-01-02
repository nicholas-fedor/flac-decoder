// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance

import "path/filepath"

// File is a file of the testbench.
type File struct {
	// Group is the directory that holds the file, such as subset.
	Group string
	// Name is the file's name.
	Name string
	// SHA256 is the SHA-256 of the file in hexadecimal.
	SHA256 string
	// Audio holds the MD5 of the audio in hexadecimal when STREAMINFO does not. A file whose format
	// changes midway has one for each run of frames of the same format.
	Audio []string
}

// BaseURL is where the working group publishes the files, at the commit that [Files] describes.
const BaseURL = "https://raw.githubusercontent.com/ietf-wg-cellar/flac-test-files/" +
	"aa7b0c6cf32994c106ae517a08134c28a96ff5b2"

// Path returns where a cache holds the file.
//
// Parameters:
//   - dir: the cache.
//
// Returns:
//   - string: the path.
func (f File) Path(dir string) string {
	return filepath.Join(dir, f.Group, f.Name)
}

// Valid reports whether the file keeps to the format.
//
// Returns:
//   - bool: whether it does.
func (f File) Valid() bool {
	return f.Group != faulty
}
