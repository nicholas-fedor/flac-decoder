// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package flac is a pure-Go decoder for FLAC, the Free Lossless Audio Codec.
//
// It decodes every bit depth and channel count of the format into the samples that the encoder took
// in, bit for bit.
//
// # Opening a Stream
//
// [OpenStream] decodes any [io.Reader], such as a network stream. [Open] decodes a file from its
// start. Both step over the metadata and find the first whole frame. Neither closes its source.
//
// # Reading Samples
//
// [Decoder.Read] fills a buffer with interleaved samples at the stream's own bit depth. It returns
// an unwrapped [io.EOF] after the last sample. [Decoder.Info] gives the sample rate, the number of
// channels and the bit depth.
//
// # Parsing Without Decoding
//
// The packages [github.com/nicholas-fedor/flac-decoder/frame] and
// [github.com/nicholas-fedor/flac-decoder/metadata] read a stream's structure, tags and pictures
// without decoding its audio. Neither imports the decoder.
package flac
