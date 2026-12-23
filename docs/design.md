# Design

This document explains how the decoder is built and why.

- [Principles](#principles)
  - [Lossless Output](#lossless-output)
  - [Damage](#damage)
  - [Untrusted Sizes](#untrusted-sizes)
  - [Dependencies](#dependencies)

## Principles

### Lossless Output

FLAC is lossless, so a decoder is either right or wrong. The encoder stores an MD5 of the unencoded audio at the start of the file. The decoder is measured by whether its samples match that MD5, across the test files in [References](references.md#test-files).

### Damage

Damage in a bitstream never ends a stream. Each FLAC frame decodes on its own, so a damaged frame spoils only itself. It becomes silence of the same length, and every later sample keeps its place.

### Untrusted Sizes

A header can claim any size its fields can hold. The decoder allocates for the data that is there, never for what a header claims.

### Dependencies

Production code imports only the standard library, so the decoder adds nothing to the module graph of a program that uses it. It is scalar Go with no assembly, so every architecture runs the same code.
