// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package survey finds out which frames in a file belong to the stream that the file starts with.
//
// A file can hold more than that stream. A download that started again repeats some of its frames. Files that were
// joined follow one another, and a damaged file can hold frames of another one. Each frame gives only a number, so
// such a file has frames that seem to belong at the same place.
//
// Frames whose numbers go on from one to the next make up a stretch. The package finds out which stretches come from
// the same stream. Their numbers and the bytes between them mostly show it. Where two stretches have the same numbers,
// it compares a few frames of their audio.
//
// There are two functions:
//   - [Measure] finds where the stream ends when a file is opened. It first looks at a few frames, and goes through
//     every header when those do not show enough.
//   - [Find] moves to a sample of the stream, and not to a frame of another one with the same number.
package survey
