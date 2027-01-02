// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package walk goes through the frames of a FLAC stream, and moves to a sample in it.
//
// A stream can be damaged, and damage never ends the walk. A [Walker] passes over the bytes that are not a whole frame
// and goes on with the next frame that is. Silence takes the place of the frames that are missing, so every later
// sample keeps its index.
//
// There are two ways to use a walker:
//   - [Walker.Read] gives the samples of one frame after another, from the first one that [Walker.Start] finds.
//   - [Walker.Locate] moves to a sample in a file. It decodes a frame here and there, and the numbers in them show
//     which way to go on.
//
// A file can also hold frames that are none of the stream's own. The walker does not look for them. It reports when
// the numbers do not fit together, and keeps to the parts of the file that its caller sets.
package walk
