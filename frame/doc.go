// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package frame parses FLAC frame headers and finds frames.
//
// It imports nothing of the decoder, so a program that needs only a stream's format or its frames
// can use it alone.
//
// # Headers
//
// [Parse] reads a header into a [Header], and rejects reserved and forbidden values and a header
// whose CRC-8 does not match. A Header gives the frame's block size, sample rate, channels, bit
// depth and coded number. [Header.FirstSample] turns the coded number into the frame's place in the
// stream.
//
// # Finding Frames
//
// A header does not give its frame's size. [Find] finds the next header, and [Size] finds where a
// frame ends by its CRC-16 and the header after it. Audio data can look like a header by chance, so
// a header alone does not prove a frame. [CheckCRC] checks the CRC-16 of a whole frame.
package frame
