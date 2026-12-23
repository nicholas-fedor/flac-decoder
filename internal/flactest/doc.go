// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package flactest builds FLAC bitstreams for tests.
//
// It builds frame headers, subframes, frames, metadata blocks and Ogg pages. It encodes from its own field
// definitions, so the decoder is not checked against itself.
//
// [Source] gives the bytes of a frame a few at a time. [Digest] takes the MD5 of decoded samples.
package flactest
