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
// start, finds its length and can seek. Both step over the metadata and find the first whole frame.
// A stream that is joined midway starts there. When it is joined inside its very first frame, it starts at
// sample 0 with silence for that frame. Neither function closes its source.
//
// The stream can be a native one or the first FLAC stream in an Ogg file. Both functions tell the two apart.
//
// # Reading Samples
//
// [Decoder.Read] fills a buffer with interleaved samples at the stream's own bit depth. It returns
// an unwrapped [io.EOF] after the last sample. [Decoder.Info] gives the sample rate, the number of
// channels and the bit depth. [Decoder.StreamInfo] gives what the stream declares of itself, such as its length.
//
// The format can change midway, as where a stream of another format follows. Read then gives [ErrFormatChanged] once.
// Info describes the samples after that, which the next Read gives. A program that plays one format can stop there.
//
// # Seeking
//
// [Decoder.Seek] moves to any sample of a file, with or without a seek table. [Decoder.Len] and
// [Decoder.Position] give the length and the place in it. All three count each group of channels as
// one sample.
//
// # Damage
//
// Damage never ends a stream. The numbers of the whole frames show where others are damaged or missing.
// [Decoder.Read] gives silence of the same length for those, so every later sample keeps its place. Frames
// that are missing without a trace give silence for at most 5 seconds and at most 50 blocks. One whole block
// always counts, even when it is longer than 5 seconds. After a longer gap, [Decoder.Position] jumps ahead.
// [Decoder.Stats] counts what was lost.
//
// A stream that ends inside a frame, or before the length that STREAMINFO gives, ends with
// [io.ErrUnexpectedEOF] in place of [io.EOF]. When silence for the last frame completes that length, it
// ends with [io.EOF], and only [Decoder.Stats] shows the loss. The length says nothing once the numbers of the
// frames have started again, as where another stream follows.
//
// An Ogg stream with audio also marks its last page. The decoder goes by that when the length says nothing or is too
// low. A stream without that page, or cut inside it, then ends with [io.ErrUnexpectedEOF]. It ends with [io.EOF] when
// damage to that page or other bytes after it can hide the mark. Damage that makes the page seem longer than the file
// looks like a cut.
//
// # Parsing Without Decoding
//
// The packages [github.com/nicholas-fedor/flac-decoder/frame] and
// [github.com/nicholas-fedor/flac-decoder/metadata] read a stream's structure, tags and pictures
// without decoding its audio. Neither imports the decoder.
package flac
