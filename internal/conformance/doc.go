// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package conformance proves the decoder against the FLAC decoder testbench of the IETF's cellar
// working group.
//
// The files take up about 296 MB, so they live in a local cache rather than with the code. [Fetch]
// fills the cache and checks each file. [Files] lists them.
//
// A file proves the decoder when the decoded samples match the MD5 of the audio, which most files
// hold in STREAMINFO. [File] gives it for the others.
package conformance
