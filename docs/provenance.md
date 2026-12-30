# Provenance

Any source may be studied, and its algorithms and behavior adopted. Code and data are adapted only from sources in the public domain or under a permissive licence. The [references](references.md) list every source.

Each part of the decoder gets a row here in the change that adds it. The row names what the part was written from, with the licence of any code it adapts. A row without a licence adapts no code.

## Parts

| Part | Written from |
| --- | --- |
| `frame`: header fields, values and CRC-8 | RFC 9639, section 9.1 |
| `frame`: coded numbers in more bytes than they need | libFLAC, src/libFLAC/bitreader.c (`FLAC__bitreader_read_utf8_uint32` and `FLAC__bitreader_read_utf8_uint64`) |
| `frame`: coded numbers of old variable block size streams | RFC 9639, appendix B.1. libFLAC, src/libFLAC/stream_decoder.c (`read_frame_header_`) |
| `frame`: CRC-16 and the end of a frame | RFC 9639, section 9.3 |
| `frame`: folding the data of a CRC-16 | The method of "Chorba", with a multiple of the polynomial in RFC 9639, section 9.3 |
| `metadata`: block headers and the fields of every block | RFC 9639, section 8 |
| `metadata`: tags before the stream marker | ID3v2.4, sections 3.1 and 3.4. libFLAC, src/libFLAC/stream_decoder.c (`find_metadata_` and `skip_id3v2_tag_`) |
| `metadata`: limit of 100,000 tags | libFLAC, src/libFLAC/stream_decoder.c (`read_metadata_vorbiscomment_`). RFC 9639, section 11 |
| `internal/ogg`: page headers and their checksum | RFC 3533, section 6 |
| `internal/ogg`: the first page of a FLAC stream, and metadata that ends with its page | RFC 9639, section 10.1. FFmpeg, libavformat/oggparseflac.c (`old_flac_header`), for streams that start with the native marker |
| `internal/ogg`: streams side by side and one after the other | RFC 3533, section 4. libFLAC, src/libFLAC/ogg_decoder_aspect.c, which also remembers the streams that start together, and takes the next stream after the flag for the last page. RFC 9639, section 10.1, for the metadata after the first page |
| `internal/ogg`: the end of a stream, and a stream whose first page is lost | RFC 3533, section 6, for the flag of the last page. FFmpeg, libavformat/oggdec.c (`ogg_read_page`), for a page with an unknown number |
| `internal/ogg` and `internal/walk`: a missing last page as a sign of a cut | RFC 3533, sections 4 and 6. RFC 7845, section 3, which calls an Ogg Opus stream without that page truncated. libFLAC, src/libFLAC/ogg_encoder_aspect.c, FFmpeg, libavformat/oggenc.c (`ogg_write_pages`), and GStreamer, ext/ogg/gstoggmux.c, which all set the flag |
| `internal/ogg`: a first page that comes again | RFC 3533, section 4, for the number that only one stream has. libogg, src/framing.c (`ogg_stream_pagein`), FFmpeg, libavformat/oggdec.c (`ogg_read_page`), and libFLAC, src/libFLAC/ogg_decoder_aspect.c, which all go on with the stream of that number |
| `internal/ogg`: the search for the next page after damage | libogg, src/framing.c (`ogg_sync_pageseek`) |
| `internal/bits`: Rice codes and the size limit of a residual sample | RFC 9639, sections 9.2.7.2 and 9.2.7.3 |
| `internal/subframe`: subframe headers, wasted bits and the four types | RFC 9639, sections 9.2.1 to 9.2.6 |
| `internal/subframe`: running sums for the fixed predictors | RFC 9639, section 9.2.5, whose predictors are repeated differences |
| `internal/subframe`: partitions of the residual | RFC 9639, sections 9.2.7 and 9.2.7.1 |
| `internal/subframe`: a first partition with no residual | libFLAC, src/libFLAC/stream_decoder.c (`read_residual_partitioned_rice_`) |
| `internal/block`: stereo and the extra bit of a difference | RFC 9639, section 4.2 |
| `internal/block`: rejecting samples outside the bit depth | libFLAC, src/libFLAC/stream_decoder.c (`read_frame_`) |
| `internal/timeline`: what the coded numbers count | RFC 9639, sections 9.1.5 and 11 and appendix B.1. Frames with numbers in a row, from FFmpeg, libavcodec/flac_parser.c |
| `internal/timeline`: silence for gaps and its limits | libFLAC, src/libFLAC/stream_decoder.c (`read_frame_`) |
| `internal/timeline` and `internal/walk`: the start of a stream that is joined midway | RFC 9639, section 10.1, on the first sample number of an Ogg stream, and section 8.5.1, by which a seek point with the offset 0 names the first frame. libFLAC, src/libFLAC/stream_decoder.c (`read_frame_`), which gives no silence before the first frame |
| `internal/source` and `metadata`: the marker after other bytes | RFC 9639, section 8.2. libFLAC, src/libFLAC/stream_decoder.c (`find_metadata_`) |
| `internal/source` and `internal/walk`: the STREAMINFO of a stream after one without audio | RFC 9639, sections 6, 8.2 and 9.1.4, for the block that comes first in every stream and describes that stream alone. libFLAC, src/libFLAC/stream_decoder.c (`reset_decoder_internal_` and `FLAC__stream_decoder_finish_link`), which forgets it before the next Ogg stream |
| `internal/source`: Ogg as a native stream with gaps in its offsets | libFLAC, src/libFLAC/stream_decoder.c (`read_callback_ogg_aspect_`). dr_flac (`drflac__on_read_ogg` and `drflac_oggbs__goto_next_page`) |
| `internal/walk`: no use of a seek table in Ogg | RFC 9639, section 8.5 |
| `internal/walk`: the length from the last frame | libFLAC, src/libFLAC/stream_decoder.c (`FLAC__stream_decoder_find_total_samples`) |
| `internal/survey`: the end of a stream that another one or a repeat follows | RFC 9639, sections 8.2, 9.1.5 and 11. libFLAC, src/libFLAC/stream_decoder.c (`seek_to_absolute_sample_`), which rejects numbers that go down, and (`FLAC__stream_decoder_get_total_samples`), which gives the length in STREAMINFO as it is. FFmpeg, libavcodec/flac_parser.c, which counts each frame in blocks of its own size |
| `internal/survey`: a stream that starts again | RFC 9639, section 8.2, which gives a stream one STREAMINFO and one MD5 of its audio. FFmpeg, libavcodec/flacdec.c (`flac_decode_frame`), which goes on after a second STREAMINFO. No source ends a stream at a number that is 0 again |
| `internal/survey` and `internal/walk`: a marker between two frames as the start of another stream, or as a copy | RFC 9639, section 6, which puts the marker at the beginning of a stream, and section 8.2 on STREAMINFO. libFLAC, src/libFLAC/stream_decoder.c (`frame_sync_`), which looks for no marker among the frames. FFmpeg, libavcodec/flacdec.c (`flac_decode_frame`), which steps over an inline header |
| `internal/walk` and `internal/timeline`: seeking | RFC 9639, sections 8.2, 8.5, 9.1.5 and 11. libFLAC, src/libFLAC/stream_decoder.c (`seek_to_absolute_sample_`). dr_flac (`drflac__seek_to_approximate_flac_frame_to_byte`), which trusts only whole frames |
| `internal/walk`: going on after a change of format | RFC 9639, sections 9 and 10.1 and appendix C.8. libFLAC, src/libFLAC/stream_decoder.c (`FLAC__stream_decoder_finish_link`), which waits for its caller between two Ogg streams. FFmpeg, libavcodec/flacdec.c (`flac_decode_frame`), which goes on with another sample rate or number of channels |
| `internal/walk`: the limit of the work on failed frames | RFC 9639, section 11. FFmpeg, libavcodec/flac_parser.c, and Symphonia, symphonia-bundle-flac/src/parser.rs, which both limit the headers they try for one frame |
| `internal/conformance`: the list of files | FLAC decoder testbench, commit `aa7b0c6` |
| `internal/conformance`: the MD5 of the audio that a file does not hold | Computed from the output of libFLAC 1.5.0 |
