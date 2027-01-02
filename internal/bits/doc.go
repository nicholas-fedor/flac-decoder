// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package bits reads the numbers of a FLAC frame from its bits.
//
// A frame does not give its size, so a [Reader] starts with the bytes at hand and asks a [Source]
// for more when it runs out. Bits are read from the most significant one of each byte.
//
// A Reader keeps its first error and gives zeros from then on. A caller can read many numbers and
// check [Reader.Err] once.
package bits
