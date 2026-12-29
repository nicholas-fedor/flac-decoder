# References

These are the sources behind the decoder. [Provenance](provenance.md) says which parts each one shaped.

## Standards

| Name | Document | Role |
| --- | --- | --- |
| RFC 9639 | "Free Lossless Audio Codec (FLAC)", December 2024. <https://www.rfc-editor.org/rfc/rfc9639.html> | Defines the format |
| RFC 9639 errata | <https://www.rfc-editor.org/errata/rfc9639> | Corrects the RFC. Verified errata 8256 and 8810 change no decoding rule |
| RFC 3533 | "The Ogg Encapsulation Format Version 0", May 2003. <https://www.rfc-editor.org/rfc/rfc3533.html> | Defines the pages of an Ogg file |
| RFC 3533 errata | <https://www.rfc-editor.org/errata/rfc3533> | Corrects the RFC. Verified errata 6796 and 8825 change no rule for reading a page |
| RFC 7845 | "Ogg Encapsulation for the Opus Audio Codec", April 2016. <https://www.rfc-editor.org/rfc/rfc7845.html> | Says how a decoder treats an Ogg stream without its last page |
| ID3v2.4 | "ID3 tag version 2.4.0 - Main Structure", November 2000. <https://id3.org/id3v2.4.0-structure> | Defines the tags that can come before a stream |

## Decoders

| Name | Source | Licence |
| --- | --- | --- |
| libFLAC | <https://github.com/xiph/flac>, src/libFLAC | BSD-3-Clause |
| libogg | <https://github.com/xiph/ogg>, src/framing.c | BSD-3-Clause |
| dr_flac | <https://github.com/mackron/dr_libs>, dr_flac.h | Public domain or MIT-0 |
| FFmpeg | <https://github.com/FFmpeg/FFmpeg>, libavcodec/flac_parser.c, libavcodec/flacdec.c, libavformat/flacdec.c, libavformat/oggdec.c, libavformat/oggenc.c and libavformat/oggparseflac.c | LGPL-2.1-or-later. Studied only |
| GStreamer | <https://gitlab.freedesktop.org/gstreamer/gstreamer>, subprojects/gst-plugins-base/ext/ogg/gstoggmux.c | LGPL-2.0-or-later. Studied only |
| Symphonia | <https://github.com/pdeljanov/Symphonia>, symphonia-bundle-flac and symphonia-format-ogg | MPL-2.0. Studied only |

## Papers

| Name | Document | Role |
| --- | --- | --- |
| Chorba | Sam Russell, "Chorba: A novel CRC32 implementation", December 2024. <https://arxiv.org/abs/2412.16398> | Shows how to compute a CRC by adding multiples of its polynomial, without tables |

## Test Files

| Name | Source | Licence |
| --- | --- | --- |
| FLAC decoder testbench | <https://github.com/ietf-wg-cellar/flac-test-files> | CC0-1.0 |

The testbench holds 86 FLAC files in three groups.

| Group | Files | Holds |
| --- | --- | --- |
| `subset` | 64 | Files any user might play |
| `uncommon` | 11 | Valid streams that are rare, such as 32-bit audio |
| `faulty` | 11 | Files with wrong or missing metadata, or with a block size the format forbids |
