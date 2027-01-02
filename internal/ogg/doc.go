// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package ogg takes the FLAC stream out of an Ogg stream.
//
// An Ogg stream is a row of pages. Each page holds a piece of one of the streams in it, and a frame can go on
// from one page to the next. [Reader] joins the pieces of the FLAC stream, which gives the bytes of a native
// one. It gives the place of each byte in the file as well, so that a decoder can search the file.
//
// The package knows pages, not frames. A frame proves itself with its own checksums, so a damaged page
// still gives its bytes.
package ogg
