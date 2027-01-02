// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package timeline turns the numbers in frame headers into sample positions, and uses them to find a sample in a file.
//
// Every frame header has a number. In some streams it is the index of the first sample in the frame. In others it is
// the index of the frame itself, and the header does not always say which. [Position] works this out as the headers
// come in. It also tells how many silent samples stand in for missing frames.
//
// [Search] finds the frame that holds a sample. [Search.Aim] gives the offset to look at next, and [Search.Narrow]
// takes the position of the frame found there.
//
// These types describe the file:
//   - [Place] is an offset with the index of the sample there.
//   - [Frame] is a frame header with its place.
//   - [Scope] is the range that the decoder stays in, mostly the whole stream, with what is known of its length.
//   - [Part] is a range in which the indexes only go up. A file with repeated or foreign frames can have several.
//
// The package does not read or decode anything. The caller passes in the headers.
package timeline
