// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package flactest builds FLAC bitstreams for tests.
//
// It builds frame headers, subframes, frames, metadata blocks and Ogg pages. [Noise] and [Silence] make the samples of
// a frame, and a [Recording] holds the frames of a stream. The package encodes from its own field definitions, so the
// decoder is not checked against itself.
//
// [Source] gives the bytes of a frame a few at a time. [BrittleFile], [HiccupFile] and [Steps] are readers that can
// fail. [ReadAll] and [ReadGroups] play a stream, and [Digest] takes the MD5 of its samples.
package flactest
