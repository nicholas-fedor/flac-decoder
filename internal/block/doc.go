// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package block turns the bits of a frame into the samples of its channels, and gives them out as they are asked for.
//
// [Block.Decode] decodes the subframes, and puts channels that are stored as a difference back together. It takes the
// bytes for a frame only when every sample fits the bit depth and the CRC-16 matches. The samples then wait in the
// block until [Block.Interleave] has given all of them, so a caller can take any number at a time.
//
// The caller sets [Block.Silence] when samples are missing. The block gives that silence before the frame, if it has
// one.
package block
