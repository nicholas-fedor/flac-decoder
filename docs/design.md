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
- [Frame Decoding](#frame-decoding)
  - [Bits](#bits)
  - [Subframes](#subframes)
  - [Stereo](#stereo)
  - [Proving a Frame](#proving-a-frame)
- [Decoder](#decoder)
  - [Opening a Stream](#opening-a-stream)
  - [Format](#format)
  - [Reading Samples](#reading-samples)
  - [Buffering](#buffering)
- [Conformance](#conformance)

## Principles

### Lossless Output

FLAC is lossless, so a decoder is either right or wrong. The encoder stores an MD5 of the unencoded audio at the start of the file. The decoder is measured by whether its samples match that MD5. [Conformance](conformance.md) has the results.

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

When the marker is missing or the blocks lead into the audio, Read has already read some of the first frame. It returns those bytes in `Blocks.Excess`, so a caller that cannot seek back loses nothing.

#### Tags

A Vorbis comment is a list, not a map. The same name can come more than once, such as `ARTIST` for a song with two artists. `VorbisComment` keeps every tag in order, and names match in any case. Only the letters A to Z have a case here, as the format defines it. Other bytes must be equal, so two names that are not UTF-8 never match by accident. The package does not interpret values. Dates, gains and the choice between two tags are up to the program.

#### Pictures

Every picture is kept with its type, since a file can hold a front cover, a back cover and more. A picture can be a URI in place of data. `Picture.URI` tells the two apart. The package never fetches one, since a URI in a file is untrusted.

## Frame Decoding

A frame holds one subframe for each channel. `internal/bits` reads its bits, `internal/subframe` turns them into the samples of a channel, and the root package puts the channels together.

### Bits

A frame does not give its size. `bits.Reader` therefore starts with the bytes at hand and asks its source for more when it runs out. The decoder needs no search for the end of a frame before it decodes, and no second try when more bytes arrive. A live stream plays each frame as soon as its last byte arrives.

A read takes its bits from a 64-bit word loaded at the current byte. The word always holds 57 more bits, and no number in a frame but a Rice code is wider than 33. A Rice code that does not fit in the word, or that comes near the end of the window, takes a slower path.

The reader keeps its first error and gives zeros from then on. A run of numbers therefore needs only one check for an error. When the bytes run out, the error is the one the source gave. The decoder can then tell the end of the stream from a failed read and from damage. `ErrOverflow` is the reader's own error. It means that a residual sample needs more than 32 bits.

### Subframes

Samples are `int64` in every stage before the output. The difference of two 32-bit channels has 33 bits, and a prediction adds up to 32 products of a sample and a 15-bit coefficient. That takes 53 bits at most, so one path serves every bit depth and no sum of a valid stream overflows.

The residual is decoded into the place of the samples, and the prediction is added to it there. A fixed predictor is a linear one whose coefficients the format sets, so both share the same loop.

| Field | subframe | libFLAC 1.5.0 |
| --- | --- | --- |
| Reserved subframe types and coding methods | Rejects them | Rejects them |
| Predictor order not below the block size | Rejects it | Rejects it |
| A first partition with no residual, only warm-up samples | Accepts it, although the format asks for more | Accepts it |
| Coefficients of 16 bits, or a negative shift | Rejects them | Rejects them |
| Bits that pad the last byte of the audio are not 0 | Ignores them, since the CRC-16 covers them | Rejects the frame |

### Stereo

A stereo frame can store the difference of its channels in place of one of them, or their average and their difference. The average loses the lowest bit of the sum. The difference has the same lowest bit, so nothing is lost. The channel that holds the difference has one more bit.

### Proving a Frame

Audio data can hold a frame header by chance. A header is taken for a frame only when these all hold:

- Its subframes decode.
- Every sample fits the bit depth. The subframes of damaged or chance data can hold larger numbers.
- The CRC-16 after the subframes matches.

## Decoder

### Opening a Stream

`OpenStream` reads STREAMINFO and steps over the other metadata. It then decodes the first whole frame, which settles the format. `Open` does the same from the start of a file.

Metadata is not needed to decode. A stream without a marker starts at the first whole frame. The bytes that `metadata.Read` returns in `Blocks.Excess` are searched too. `ErrNoStream` means that there was neither STREAMINFO nor a whole frame. A stream with STREAMINFO and no frame is valid and has no samples.

A metadata block with a wrong size leads into the audio or past the end of the stream. In the audio, chance bytes can read as the last block, so the metadata can end without an error. `Open` therefore checks that a frame header comes right after the metadata. When none does, it goes back and searches the whole file, so no frame is lost. `OpenStream` cannot go back. It starts at the first whole frame after the metadata it followed, and gives `io.ErrUnexpectedEOF` when that leads past the end.

### Format

The frame headers decide the sample rate, the number of channels and the bit depth, since STREAMINFO can be wrong. STREAMINFO only fills in what a header leaves out. When neither gives the sample rate, `Info` gives 0.

`Info` holds for the whole stream. Where a frame has another format, the stream ends. A caller has already set up its output for the first format, and samples of another one would play at the wrong speed or in the wrong channels.

### Reading Samples

`Read` gives samples as `int32`, which holds every bit depth without loss. It keeps the stream's own bit depth and does not scale, so the samples are those the encoder took in.

The samples of a frame stay in the decoder until `Read` has given all of them, so a buffer of any size works. A buffer without room for one sample of each channel gives `io.ErrShortBuffer`.

A read error loses nothing. The bytes of a frame that is not complete stay in the buffer, and the next `Read` tries again. A stream that ends inside a frame or its header gives `io.ErrUnexpectedEOF` after the last whole frame. A single byte that could start a header does not count, since an ID3v1 tag after the audio can end with the same one.

### Buffering

The buffer is a `bytes.Buffer` that holds the bytes from the start of the current frame. Each read has room for at least 32 KiB. The buffer moves its bytes to the front when they and the next read fill at most half of it, and doubles otherwise. The cost of moving stays in proportion to the bytes read.

Damage can make a frame look endless. The decoder gives a frame up once it holds 16 MiB, the largest frame size that STREAMINFO can state. The samples of a frame take at most 4 MiB, which is 65,535 samples of 8 channels. Once the first frames have sized both, decoding allocates nothing.

## Conformance

`internal/conformance` lists the files of the FLAC decoder testbench and fetches them. Its test decodes each one and compares the MD5 of the samples. [Conformance](conformance.md) describes the measurement and has the results.
