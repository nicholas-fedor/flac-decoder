# References

These are the sources behind the decoder. [Provenance](provenance.md) says which parts each one shaped.

## Standards

| Name | Document | Role |
| --- | --- | --- |
| RFC 9639 | "Free Lossless Audio Codec (FLAC)", December 2024. <https://www.rfc-editor.org/rfc/rfc9639.html> | Defines the format |
| RFC 9639 errata | <https://www.rfc-editor.org/errata/rfc9639> | Corrects the RFC. Verified errata 8256 and 8810 change no decoding rule |

## Decoders

| Name | Source | Licence |
| --- | --- | --- |
| libFLAC | <https://github.com/xiph/flac>, src/libFLAC | BSD-3-Clause |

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
