// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package source reads the bytes of a FLAC stream and finds the frame headers in them.
//
// A frame can be damaged, so the decoder has to try bytes before it knows whether they are a frame. [Source] keeps the
// bytes that it has read until [Source.Pass] uses them. When a frame fails, the search for the next one goes on inside
// the same bytes.
//
// The stream can be a native one or the one inside an Ogg file. The caller mostly does not need to know which, since
// the source leaves out the bytes that are not part of the stream. A [timeline.Place] has the offset in the file, and
// the one in the stream itself.
//
// A stream has two parts to read:
//   - The metadata comes first. [metadata.Read] takes it from the source, and [Source.EndMetadata] checks that the
//     audio starts right after it. A wrong size can lead the metadata into the audio.
//   - The frames follow. [Source.FindHeader] moves to the next frame header, and [Source.HeaderAfter] looks for one
//     without using any bytes. Either one can also stop at a marker, which can start another stream.
//
// A crafted file could make the decoder read the same bytes hundreds of times. [Work] counts them and sets a limit.
package source
