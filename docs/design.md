# Design

This document explains how the decoder is built and why.

- [Principles](#principles)
  - [Lossless Output](#lossless-output)
  - [Damage](#damage)
  - [Untrusted Sizes](#untrusted-sizes)
  - [Dependencies](#dependencies)
- [Stream Structure](#stream-structure)
  - [Frame Headers](#frame-headers)
  - [Finding Frames](#finding-frames)
  - [Metadata](#metadata)
    - [Reading Only What Is Asked For](#reading-only-what-is-asked-for)
    - [Damaged Metadata](#damaged-metadata)
    - [Tags](#tags)
    - [Pictures](#pictures)

## Principles

### Lossless Output

FLAC is lossless, so a decoder is either right or wrong. The encoder stores an MD5 of the unencoded audio at the start of the file. The decoder is measured by whether its samples match that MD5, across the test files in [References](references.md#test-files).

### Damage

Damage in a bitstream never ends a stream. Each FLAC frame decodes on its own, so a damaged frame spoils only itself. It becomes silence of the same length, and every later sample keeps its place.

### Untrusted Sizes

A header can claim any size its fields can hold. The decoder allocates for the data that is there, never for what a header claims.

### Dependencies

Production code imports only the standard library, so the decoder adds nothing to the module graph of a program that uses it. It is scalar Go with no assembly, so every architecture runs the same code.

## Stream Structure

Two packages read the structure of a stream. `frame` reads frame headers, and `metadata` reads the blocks before the audio. Neither imports the decoder or the other, so a program can use one alone.

### Frame Headers

A frame header is 6 to 16 bytes long. Its size depends on its own contents, so `frame.Parse` tells two failures apart. `ErrNoHeader` means that the bytes are not a header, whatever follows them. `ErrShortHeader` means that the bytes end too soon. A caller with a stream then knows whether to read more or to move on.

Parse rejects every reserved and forbidden value, a block size of 65,536 and a wrong CRC-8. It rejects a frame number above 31 bits too.

A coded number can take more bytes than it needs. Parse accepts that, as libFLAC does, since the CRC-8 already covers the number.

A header can leave its sample rate or bit depth to STREAMINFO. Parse gives 0 for those, since `frame` does not know the stream. The coded number counts frames or samples, depending on the header. `Header.FirstSample` turns either into a sample position.

Before July 2007, a header could not say that the block size changes. The coded numbers of such a stream count samples although its headers read as those of a fixed block size stream. Only STREAMINFO shows it, with a minimum block size below the maximum. libFLAC checks for that. `frame` does not know STREAMINFO, so the caller makes the check and uses `Header.Number` as the position.

### Finding Frames

A header does not give the size of its frame. Without decoding, the end of a frame shows only in its CRC-16 and in the header after it.

- `frame.Find` finds the next header. A header has a 15-bit sync code, reserved values and a CRC-8, so chance matches in audio data are rare. The 127 MB of audio in the `subset` test files hold four.
- `frame.Size` finds the end of a frame. That is the first header where the CRC-16 of the bytes before it matches. The two checks together leave almost no room for chance.

Find stops at a header that its window ends inside. The answer therefore does not depend on how the stream is split into windows. The last frame has no header after it, so `frame.CheckCRC` checks whether the bytes left are one whole frame.

### Metadata

#### Reading Only What Is Asked For

One block can hold 16 MiB, and most programs want only some of the blocks. `metadata.Read` takes the types to read and steps over the others. It seeks when the reader can seek. Seeking past the end of a file succeeds, so Read then reads the last byte of the block to prove that it is there.

Read stops at the first byte after the last block, which is where the audio starts. It steps over ID3v2 tags before the stream marker, which some taggers write.

A buffer for a block grows with the bytes that arrive. A block that claims 16 MiB and holds 3 bytes costs a small buffer.

#### Damaged Metadata

Tags matter to a listener even when the file is damaged, so damage costs as little as possible.

| Damage | metadata | libFLAC 1.5.0 |
| --- | --- | --- |
| The contents of a block do not fit its size | Leaves the block out, lists its type in `Malformed` and goes on | Reports bad metadata and stops reading it |
| A wrong size leads into the audio, to a block of the forbidden type 127 | Returns the blocks before it with `ErrMalformed` | Reports bad metadata at the block with the wrong size and stops reading it |
| A tag's size does not fit the block | Keeps the tags before it | Reports bad metadata and stops reading it |
| A Vorbis comment holds more than 100,000 tags | Keeps the first 100,000 | Reports bad metadata and stops reading it |
| A cue sheet has no tracks | Leaves the block out and lists its type in `Malformed` | Reports bad metadata and stops reading it |
| A tag has no equals sign | Leaves the tag out | Keeps it as it is |
| The size of a seek table is not a whole number of points | Keeps the whole points | Stops with an error |
| A picture has a reserved type | Keeps the type | Gives the type as "other" |

STREAMINFO is read wherever it comes, since some files hold it after other blocks. Its values are what the file claims. The frames decide what the audio is.

#### Tags

A Vorbis comment is a list, not a map. The same name can come more than once, such as `ARTIST` for a song with two artists. `VorbisComment` keeps every tag in order, and names match in any case. Only the letters A to Z have a case here, as the format defines it. Other bytes must be equal, so two names that are not UTF-8 never match by accident. The package does not interpret values. Dates, gains and the choice between two tags are up to the program.

#### Pictures

Every picture is kept with its type, since a file can hold a front cover, a back cover and more. A picture can be a URI in place of data. `Picture.URI` tells the two apart. The package never fetches one, since a URI in a file is untrusted.
