// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package metadata reads the metadata blocks at the start of a FLAC stream.
//
// It imports nothing of the decoder, so a program that reads a stream's tags or pictures links no
// decoder.
//
// # Reading a Stream
//
// [Read] reads the metadata from the start of a stream into [Blocks]. It reads every block that has
// content, or only blocks of the types it is given. It steps over the others by seeking when the
// reader can seek, so reading the tags of a file does not load its pictures.
//
// The stream can be a native one or the first FLAC stream in an Ogg file. Read tells the two apart.
//
// A native stream can come after bytes that are not part of it. [FindMarker] finds where it starts.
//
// # Tags
//
// A [VorbisComment] holds the tags as fields in the order of the file, repeated names included.
// [VorbisComment.Get] and [VorbisComment.Values] look up a name in any case. The package gives the
// fields as the file holds them. What a field means, such as how a date is written, is up to the
// caller.
//
// # Parsing Blocks
//
// Other containers hold the same blocks in their own way. [ParseStreamInfo], [ParseApplication],
// [ParseSeekTable], [ParseVorbisComment], [ParseCueSheet] and [ParsePicture] each parse the body of
// one block, which is what follows its four-byte header.
package metadata
