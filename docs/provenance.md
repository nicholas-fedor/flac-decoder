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
| `metadata`: block headers and the fields of every block | RFC 9639, section 8 |
| `metadata`: tags before the stream marker | ID3v2.4, sections 3.1 and 3.4. libFLAC, src/libFLAC/stream_decoder.c (`find_metadata_` and `skip_id3v2_tag_`) |
| `metadata`: limit of 100,000 tags | libFLAC, src/libFLAC/stream_decoder.c (`read_metadata_vorbiscomment_`). RFC 9639, section 11 |
