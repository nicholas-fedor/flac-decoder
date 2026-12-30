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
  - [Checksums](#checksums)
  - [Metadata](#metadata)
    - [Reading Only What Is Asked For](#reading-only-what-is-asked-for)
    - [Damaged Metadata](#damaged-metadata)
    - [Tags](#tags)
    - [Pictures](#pictures)
  - [Ogg](#ogg)
    - [Damaged Pages](#damaged-pages)
    - [More Than One Stream](#more-than-one-stream)
    - [Moving in a File](#moving-in-a-file)
- [Frame Decoding](#frame-decoding)
  - [Bits](#bits)
  - [Subframes](#subframes)
  - [Stereo](#stereo)
  - [Proving a Frame](#proving-a-frame)
- [Decoder](#decoder)
  - [Opening a Stream](#opening-a-stream)
    - [Streams Without Audio](#streams-without-audio)
  - [Format](#format)
  - [Reading Samples](#reading-samples)
  - [Positions](#positions)
  - [Gaps](#gaps)
  - [Length](#length)
  - [Seeking](#seeking)
  - [Work on Failed Frames](#work-on-failed-frames)
  - [Buffering](#buffering)
- [Performance](#performance)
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

Two packages read the structure of a stream. `frame` reads frame headers, and `metadata` reads the blocks before the audio. Neither imports the decoder or the other, so a program can use one alone. `internal/ogg` takes a stream out of an Ogg file, for `metadata` and for the decoder. `internal/source` reads the bytes for the decoder, whichever kind of file they are in.

### Frame Headers

A frame header is 6 to 16 bytes long. Its size depends on its own contents, so `frame.Parse` tells two failures apart. `ErrNoHeader` means that the bytes are not a header, whatever follows them. `ErrShortHeader` means that the bytes end too soon. A caller with a stream then knows whether to read more or to move on.

Parse rejects every reserved and forbidden value, a block size of 65,536 and a wrong CRC-8.

A coded number can take more bytes than it needs. Parse accepts that, as libFLAC does, since the CRC-8 already covers the number.

A header can leave its sample rate or bit depth to STREAMINFO. Parse gives 0 for those, since `frame` does not know the stream. The coded number counts frames or samples, depending on the header. `Header.FirstSample` turns either into a sample position.

Before July 2007, a header could not say that the block size changes. The coded numbers of such a stream count samples although its headers read as those of a fixed block size stream. One header alone mostly does not show it, so `frame` leaves the question to its caller. [Positions](#positions) has the decoder's answer. A number above 31 bits is the exception. The format has no such frame numbers, so `Header.FirstSample` takes it to count samples.

### Finding Frames

A header does not give the size of its frame. Without decoding, the end of a frame shows only in its CRC-16 and in the header after it.

- `frame.Find` finds the next header. A header has a 15-bit sync code, reserved values and a CRC-8, so chance matches in audio data are rare. The 127 MB of audio in the `subset` test files hold four.
- `frame.Size` finds the end of a frame. That is the first header where the CRC-16 of the bytes before it matches. The two checks together leave almost no room for chance.

Find stops at a header that its window ends inside. The answer therefore does not depend on how the stream is split into windows. The last frame has no header after it, so `frame.CheckCRC` checks whether the bytes left are one whole frame.

### Checksums

The CRC-16 covers every byte of a frame, so its speed counts. The decoder folds the data, which takes 128 bytes at a time and needs no table.

A CRC is the remainder of a division by a polynomial, so adding a multiple of the polynomial to the data does not change it. The coefficients are 0 or 1, so squaring a polynomial doubles its exponents and adds no terms. The 64th power of x^16 + x^15 + x^2 + 1 is therefore x^1024 + x^960 + x^128 + 1. These exponents are whole words of 64 bits apart, so adding a word to the words 1, 14 and 16 places after it clears it. Only the last 128 bytes are left in the end.

Data of at least 256 bytes is folded. The bytes that are left go through a table one at a time. So do those of a CRC-8, which covers at most 15.

A page of an Ogg file has a CRC-32 that takes the highest bit of each byte first. The standard library has a fast CRC-32 of the same polynomial that takes the lowest bit first. The two give the same remainder, in reverse, when the bits of each byte are reversed. Reversing them costs less than a table does.

### Metadata

#### Reading Only What Is Asked For

One block can hold 16 MiB, and most programs want only some of the blocks. `metadata.Read` takes the types to read and steps over the others. It seeks when the reader can seek. Seeking past the end of a file succeeds, so Read then reads the last byte of the block to prove that it is there.

Read stops at the first byte after the last block, which is where the audio starts. It steps over ID3v2 tags before the stream marker, which some taggers write. In an Ogg file, it reads whole pages, so it stops some way after the metadata.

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

### Ogg

A FLAC stream can be inside an Ogg file, which is a row of pages. A page holds up to 65,025 bytes of one stream, and a frame can go on from one page to the next. `internal/ogg` joins the pages of the FLAC stream. That gives the bytes of a native stream, so the same code reads both. libFLAC and dr_flac do it the same way.

A stream that starts with a page is Ogg, so a program does not have to tell the two apart. `metadata.Read` finds that out, since it reads the start of a stream. `internal/source` then goes on inside the Ogg file, so the metadata and the frames come from the same place.

Every run of bytes comes with its place in the file. The offsets in the decoder are those of the file for either kind of stream, so length and seeking work the same way too. The numbers in the page headers are not used for that. The frames have their own, which are exact to the sample.

#### Damaged Pages

A page has a checksum, but each frame has its own. A damaged page therefore still gives its bytes, and only the frame with the damage is lost, as in a native stream.

| Damage | ogg | libogg |
| --- | --- | --- |
| A frame, or a number in the page header | Gives the page | Leaves out the page |
| The start of the page or the size in its header | Gives the whole page, header included. That costs the frame that goes on there | Leaves out the page |
| Other bytes between two pages | Gives them, since they can hold frames | Leaves them out |
| The header names another stream of the file | Leaves out the page | Leaves out the page |

A page with a wrong checksum counts as one when another page or the end of the file comes right after it. The size in its header is then right.

Bytes between two pages would shift the metadata blocks after them, so the metadata leaves them out. They can also be a damaged page with the first frames, and a stream that cannot seek reads them only once. In the decoder, a frame header among them therefore ends the metadata, and the search for the first frame goes on there. A header that the next page or the end of the file cuts counts too when both bytes of its sync code are there. A header that only the bytes read so far cut is judged once the rest of it is read, so the size of the reads never decides where the metadata ends. Damage to the first page can put the start of the metadata itself outside the pages. The metadata then goes on there up to the next page.

A live stream can stop for a while, and a source can fail. Bytes outside the pages therefore come out as soon as they can start neither a page nor a frame header. Only the bytes at the end that still can wait for more.

A crafted file can hold the start of a page every few bytes, each with a checksum over the same 64 KiB. Bytes whose checksum has failed once are therefore not checked again, unless another page comes right after them.

#### More Than One Stream

An Ogg file can hold several streams side by side, such as the audio and the video of a film. They start together, and the reader takes the first one that is FLAC. It leaves out the pages of the others.

One Ogg stream can also follow another. Streams that start together form a group. A first page that comes after any other kind of page starts the next one. `Read` plays on into the next FLAC stream, and `Len` ends before it.

A FLAC stream can also end before its audio, as where a download breaks off right after it has started. The first page of the next stream then follows that of the broken one, so both seem to start together. RFC 9639 gives a FLAC stream in Ogg more metadata after its first page, and the metadata of all streams in a group comes before their audio. When the audio of the second stream comes before any other page of the first one, the first one has broken off. The reader then goes on with the second one. When several streams come after the broken one, it takes the first of them that has gone on.

That only holds for a first stream in the format of RFC 9639. A stream that starts with the native marker, as in the files of old encoders, can hold all of its metadata there. Such a stream still counts. The flag for the last block in STREAMINFO changes nothing here, since the format asks for more metadata after it in any case.

A damaged page, or bytes that belong to no page, can hide a page of the first stream. When they come after the first pages of all streams, the first one still counts. It also counts while a move has passed over pages that could be its own. A page that is missing without a trace shows nothing. When the only metadata page of the first stream is lost in that way, the second one can play instead. A stream whose only page has the flag for the last page is complete, and the next FLAC stream starts another group. libFLAC goes on to the next stream only after that flag.

The STREAMINFO of the broken stream says nothing of the second one. The reader therefore holds a first page back until the next page shows whether its stream goes on. It does the same in a later group. When the first page comes several times in a row, only the last copy counts. When another stream takes its place, the STREAMINFO of that one comes instead. The reader has gone past the rest of that metadata by then, and the audio comes next. The metadata therefore counts as complete, so a damaged first frame still gives silence. The first page can also be out already, since its STREAMINFO has the flag for the last block or bytes that belong to no page follow it. The STREAMINFO of the other stream then comes after it, and the decoder takes the newer one.

A stream can also break off later in its metadata. The metadata then ends before the first page of the next stream, and [starts again](#streams-without-audio) there. A damaged first page with another number, while the streams of a group start, is that of a stream beside the first one. The reader leaves it out.

The first page of the same stream can also come again, as where a download has started again. RFC 3533 gives every stream of a file a number of its own. libogg, libFLAC and FFmpeg therefore go on with the stream when a later group has its number.

`Open` does not take the number for proof. Some programs number the streams of every file in the same way, and two such files can follow each other. The rules for [native files](#length) decide instead, since they compare the audio. A later group can also have no FLAC stream. It ends the stream, unless all of its numbers are also in the first group. The first page of the FLAC stream can then be lost.

Damage can destroy the first page of the next stream, as it can where a recording of a web radio goes from one song to the next. The pages after it then have a number that the reader does not know. The first intact one of them that holds audio starts the next group. FFmpeg also takes a page with an unknown number for the start of another stream. Two FLAC streams side by side are told apart by their first pages. When the first page of the second one is lost too, its audio plays in between that of the first one.

`Open` takes the end of the stream from the pages, which are exact where the [numbers of the frames](#length) are not. While it looks for the length, the stream ends with the first group, or with the last of the groups right after it whose FLAC stream has the same number.

| What `Open` meets | What it shows |
| --- | --- |
| Anything after an intact page with the flag for the last page of the stream | The stream has ended |
| A later group with another FLAC stream | The stream has ended, whatever comes after that group |
| A later group without a FLAC stream, once a page after its first pages has a number that the first group does not have | The stream has ended, whatever comes after that group |
| A later group whose FLAC stream has the same number | Nothing yet. The rules for [native files](#length) tell |
| After a move, an intact page of a stream that the group does not hold | The stream has ended |
| Numbers that start again between two pages of the group | The stream repeats frames |
| Numbers that start again outside those pages, as where a native file follows an Ogg file | Another stream can start there. The rules for [native files](#length) tell |

The flag of a damaged page can be wrong, so it does not count. Until an intact page shows the number of the FLAC stream, a move cannot tell which group it lands in. The pages in between are then read too.

The length can still be wrong in these cases:

- Damage in several places hides where a stream ends, such as in both pages at the end of one stream and in the first frame of the next.
- A later group holds a second FLAC stream, and a move into the group comes to a page of that one first. The reader takes the page for the start of a group without the first stream, so the stream can seem to end there.
- A move passes over the group that ends the stream, or leads to one of its first pages. It then comes to a later group with the number of the stream, so the stream can seem to go on there. When the frames there go past the length in STREAMINFO, `Open` reads the pages in between and finds the end.

The first page of a FLAC stream names it. A stream that is joined midway has no such page. A page then shows it when one of its packets starts as a frame. The oldest FLAC streams in Ogg start with the native marker instead, and are read too.

#### Moving in a File

Only the header of a page tells which stream its bytes belong to, and it can lie 65,306 bytes before the last one of them. The reader goes back that far on every move. A move in an Ogg file therefore reads up to 64 KiB more than one in a native file. Going on right after a frame that ends its page is no move, since no byte of the stream lies in the header after it.

One stream can end long before another, such as the audio of a film before its video. A search for a frame stops before a page that starts after the bytes that it covers. Without that, each probe of `Open` would read the rest of the video.

Damage can still make `Open` look for a frame past the end of the audio, once for each repeat of a frame that is lost. The first such search reads the rest of the video, up to the end of the file or to where the next stream starts. The reader then remembers where the video starts, and no later search in the same group goes past that. In another group, the pages with the same numbers can belong to other streams. The reader only remembers this while `Open` looks for the length. `Read` and `Seek` can still learn where a group starts, and what they skip counts as [work](#length).

## Frame Decoding

A frame holds one subframe for each channel. `internal/bits` reads its bits, `internal/subframe` turns them into the samples of a channel, and `internal/block` puts the channels together.

### Bits

A frame does not give its size. `bits.Reader` therefore starts with the bytes at hand and asks its source for more when it runs out. The decoder needs no search for the end of a frame before it decodes, and no second try when more bytes arrive. A live stream plays each frame as soon as its last byte arrives.

A read takes its bits from a 64-bit word loaded at the current byte. The word always holds 57 more bits, and no number in a frame but a Rice code is wider than 33.

Most of a frame is Rice codes, and a word mostly holds several of them. A run of codes therefore keeps its word and loads another only when the next code does not fit in what is left. A code that does not fit in a whole word, or that comes near the end of the window, takes a slower path.

The reader keeps its first error and gives zeros from then on. A run of numbers therefore needs only one check for an error. When the bytes run out, the error is the one the source gave. The decoder can then tell the end of the stream from a failed read and from damage. `ErrOverflow` is the reader's own error. It means that a residual sample needs more than 32 bits.

### Subframes

Samples are `int64` in every stage before the output. The difference of two 32-bit channels has 33 bits, and a prediction adds up to 32 products of a sample and a 15-bit coefficient. That takes 53 bits at most, so one path serves every bit depth and no sum of a valid stream overflows.

The residual is decoded into the place of the samples, and the prediction is added to it there.

- **Linear predictors** add up a product for each sample before the current one, up to their order. The first 32 samples of a block go through a plain loop. Every later sample has 32 before it, so its products come from fixed places, in steps of four. No loop over the coefficients is left, and no index needs a check. An order that is not a multiple of four counts as the next one that is, with coefficients of 0 for the oldest samples.
- **Fixed predictors** need no products. Their residual of order 1 holds the difference of each sample from the one before it, and each order above that takes the differences once more. As many running sums as the order undo that.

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

Audio data can hold a frame header by chance. `internal/block` takes a header for a frame only when these all hold:

- Its subframes decode.
- Every sample fits the bit depth. The subframes of damaged or chance data can hold larger numbers.
- The CRC-16 after the subframes matches.

## Decoder

`internal/walk` goes through the frames of a stream. It finds the first one, puts silence in the place of damaged and missing ones, and moves to a sample. It takes every whole frame of the right format for one of the stream. `internal/survey` finds out which frames are the stream's own, and tells the walk which parts of a file to keep to. Only `Open` and `Seek` need it, since a stream that cannot seek plays every frame that comes.

### Opening a Stream

`OpenStream` reads STREAMINFO and the first point of the seek table, and steps over the other metadata. It then decodes the first whole frame, which settles the format. `Open` does the same from the start of a file. In a native file it reads the whole seek table, since only a seek there uses the other points.

A crafted stream can have metadata without an end, and the pages of other streams in an Ogg file can go on for gigabytes. The decoder therefore checks before every read whether the context of `Open`, `OpenStream` or `Seek` has ended.

Metadata is not needed to decode. A stream without a marker starts at the first whole frame. The bytes that `metadata.Read` has read on the way are searched too. `ErrNoStream` means that there was neither STREAMINFO nor a whole frame. A stream with STREAMINFO and no frame is valid and has no samples.

A metadata block or a tag with a wrong size leads into the audio or past the end of the stream. In the audio, chance bytes can read as the last block, so the metadata can end without an error. The decoder therefore checks that a frame header comes right after the metadata. When none does, it goes back and searches the metadata for frames too, so no frame is lost. One case is left. A wrong size can lead exactly to a later frame, and that looks the same as a recording that starts midway. The frames before it are then lost.

`Open` goes back to where the metadata starts and reads it again. It keeps nothing of the metadata of an Ogg file. `OpenStream` cannot seek, so what the metadata has read stays in the buffer until a frame follows it. A search would pass over most of those bytes, since it stops only at a frame header, at the marker of the stream or at a page of an Ogg file. The bytes before the first of these are given up at once, so a stream mostly holds nothing of the pictures that it steps over.

A picture can hold a frame header by chance, and the bytes after it then stay in the buffer. The buffer is full at 16 MiB, since no frame is larger. The last quarter of a full buffer then tells what the metadata has led over. Audio goes on to the last byte read. So when that quarter holds a whole frame or a page of an Ogg file, the metadata ends, and the search goes back to the first header. Otherwise the header was chance, or it belongs to a stream inside the metadata. The first three quarters are then given up, and the metadata goes on. The last quarter stays, since the audio can have started in it. A valid stream can still mislead `OpenStream` when its metadata holds a frame header and then whole frames more than 12 MiB later. `Open` follows such metadata to its end.

A search stops at the marker of the stream only until `metadata.Read` has read it. Otherwise every stream would hold all of its metadata. A later marker in the metadata still stops it, since a [stream without audio](#streams-without-audio) can have broken off before that. `OpenStream` then holds the bytes from there on. A tag with a wrong size can lead over the marker, and the search then finds it. The metadata after that marker can fill the buffer before any audio comes. The metadata therefore also ends when the blocks after the marker reach into the last quarter of a full buffer.

Bytes that `metadata.Read` does not know can come before a stream, such as a tag of another format. When a stream does not start with its marker, the decoder looks for the marker among the bytes that it passes over on the way to the first whole frame. libFLAC looks for the marker in much the same way. Other data can hold the four bytes of the marker, as an MP4 file does. The header of STREAMINFO therefore has to follow them, since that block comes first in every stream. The decoder reads the metadata from the marker on, as at the start of a stream.

The decoder also looks for a page of an Ogg file among the bytes that it passes over, and goes on inside that file. Ogg can therefore come after other bytes too. An Ogg file whose first page is damaged or missing goes on with the next one. When only the start of the first page is damaged, the marker and STREAMINFO in it are read as those of a native stream. The next page then comes in the place of a metadata block, which it would claim to be 6.7 MB long. `metadata.Read` ends there with `ErrMalformed`, so a live stream does not wait for that many bytes.

#### Streams Without Audio

A stream can end before its first frame, as where a download or a web radio breaks off and starts again. The next stream has its own STREAMINFO, and nothing in the first one describes it. RFC 9639 lets a frame leave its bit depth to STREAMINFO, so with the wrong one the audio does not play at all. libFLAC forgets the STREAMINFO of an Ogg stream before it reads the next one. In a native file, it looks for no marker after the metadata.

The decoder takes the STREAMINFO of the stream whose frames play. The metadata of a stream can hold the marker of other data, so a later marker counts in two cases only:

- It comes right after the metadata of the stream before it. In an Ogg file, that metadata also ends where a page starts another stream. Bytes at that place do not read as the start of a stream by chance.
- The blocks after it lead right to a frame header, to the sync code of a damaged one, or to another marker. This finds the next stream when the first one has broken off inside a block, whose size then leads somewhere into the next stream.

The same holds for a stream without audio after a song.

The metadata can also hold a whole FLAC file, as in an application block. That one does not play while a frame header comes right after the metadata, or the sync code of a damaged one. When damage has destroyed the sync code too, nothing tells the two files apart, and the inner one can play first. The same goes for a stream after a song when its metadata is larger than 1 MiB. A stream that has broken off inside a large picture looks the same, and is far more common.

In these cases, the STREAMINFO of an earlier stream can still count:

- The first stream has broken off inside its metadata, and damage has destroyed the sync code of the first frame of the next one.
- The metadata of the next stream is larger than 1 MiB or has more than about 120 blocks, and does not come right after that of the first one.
- A file has more than 32 markers that lead nowhere, and one more for each MiB of the file. A crafted file could otherwise keep the decoder busy for seconds.
- A native stream follows an Ogg stream that has broken off. `OpenStream` can then have gone past its metadata, and may play nothing of it. `Open` goes back.

### Format

The frame headers decide the sample rate, the number of channels and the bit depth, since STREAMINFO can be wrong. STREAMINFO only fills in what a header leaves out. When neither gives the sample rate, `Info` gives 0.

RFC 9639 allows a stream to change its sample rate, channels or bit depth between two frames, and leaves it to a decoder whether it plays on. In Ogg, it asks for a new stream after the old one. The same happens where one file follows another. A caller has set up its output for the first format, and samples of another one would play at the wrong speed or in the wrong channels. `Read` therefore never mixes two formats. It gives `ErrFormatChanged` once between them, and `Info` already describes the new format then. A caller that stops at any error stops there. The one that goes on needs no new decoder, which could not start in a stream that cannot seek without losing the bytes already read.

The walk decodes the first frame of the new format twice. The first time, it only finds that the format differs. The frame then stays in the buffer until the caller has heard of the change. So no second block of samples has to be kept.

- **Position:** a number that goes back starts another stream, and the index starts again with it. Any other number belongs to the same stream, which then goes on in the new format. A second stream that starts above the end of the first one looks the same. The index then goes on too, and the length in STREAMINFO still shows a cut.
- **Damage:** damaged frames before the change give silence when they have the old format. Those of the new format before its first whole frame give none, since the silence would belong to neither side of the change. `Resyncs` counts them.
- **Foreign frames:** a whole frame of another format between those of the stream gives two changes. The stream then goes on where it was, with the length and the numbering that it had. A frame belongs to the one of the two that lacks fewer samples before it. When both lack the same, it belongs to the one with its format. The decoder remembers only the stream before the last change for that. When the stream repeats some of its frames right after the foreign one, their numbers go back. That looks like another stream that was joined midway. The numbering and the length of the stream are then lost, so `Position` can be wrong there and a cut at the end does not show.
- **Length and seeks:** `Len` and `Seek` count the samples up to the first change. The numbers of another stream start again, so an index alone could not name its samples. A seek goes back to the first format.
- **STREAMINFO:** the decoder notes the STREAMINFO of each stream that it passes over. Its length and its sizes then count in place of the old ones. The header of the first new frame can leave its sample rate or bit depth to it. This holds only where the numbers go back, since damage can leave foreign metadata inside a stream. The later frames of that stream go by the same STREAMINFO. When foreign metadata comes with foreign frames, the headers of the stream after them have to give their format themselves. `StreamInfo` gives it once the format has changed. When the format changes without a new STREAMINFO, the old one stays. The metadata of a stream can hold the marker of other data, so the first marker after a frame counts. A later one before the next frame counts only when it starts the next of several [streams without audio](#streams-without-audio).
- **Metadata of a later stream:** an application block or a picture can hold whole frames, which are no audio. The decoder therefore follows the sizes of the blocks after the marker. When a frame header comes right after the last block, it goes on there. Otherwise a size can be wrong, so it searches the metadata for frames, as at the start of a file. In these cases, frames inside the metadata still play:
  - The metadata takes more than 1 MiB. Damage can make a block look that large, and a live stream would then wait for bytes that are audio.
  - It has more than about 120 blocks. Without a limit, a crafted file could make the decoder follow thousands of blocks for every frame.
  - The stream ends inside its metadata or has no frame.
  - A read fails inside the metadata, or the header of the first frame is damaged.

  A decoder from `Open` follows the blocks only after the end that it has found. Frames before that end count toward `Len`, also when they lie in such a block, so `Read` and `Seek` give them too.

libFLAC gives its callback each frame with its own format, and goes on. It reads the metadata of a later stream only in a chained Ogg file, where it can also stop at the end of each stream until the caller tells it to go on. FFmpeg goes on after a change of the sample rate or the channels, and refuses another bit depth.

`StreamInfo` gives STREAMINFO apart from `Info` and `Len`, since those go by the frames. A stream that cannot seek shows its length nowhere else, but that length can be wrong. `Len` therefore never returns it.

### Reading Samples

`Read` gives samples as `int32`, which holds every bit depth without loss. It keeps the stream's own bit depth and does not scale, so the samples are those the encoder took in.

The samples of a frame stay in the decoder until `Read` has given all of them, so a buffer of any size works. A buffer without room for one sample of each channel gives `io.ErrShortBuffer`.

A read error loses nothing. The bytes of a frame that is not complete stay in the buffer, and the next `Read` tries again.

A stream that was cut ends with `io.ErrUnexpectedEOF` in place of `io.EOF`. Any of these shows the cut:

- The stream ends inside a frame or its header. A single byte that could start a header does not count, since an ID3v1 tag after the audio can end with the same one.
- The frames end before the length that STREAMINFO gives. Nothing else in a native stream shows a cut between two frames. The length does not count once the numbers of the frames have started again, as they do where one file follows another. A decoder from `Open` knows where the first stream ends, so a repeat before that end does not matter.
- An Ogg stream lacks its last page, or ends inside it. RFC 3533 gives that page a flag. This counts when STREAMINFO has no length, when the stream goes past that length, and when the length does not count. A stream that ends exactly at that length is complete without the flag.

The flag matters most without a length. FFmpeg writes none into an Ogg file, and a live stream has none. `flac`, FFmpeg and GStreamer set the flag on every stream with audio that they finish, so such a stream without it was broken off. `flac` and FFmpeg leave it out when a stream has no audio. A missing flag therefore counts only after a frame. libFLAC and FFmpeg read such a stream to its end and report nothing. RFC 7845 calls an Ogg Opus stream without the flag truncated, and asks decoders to play it. This decoder plays all of its frames too, and only the error at the end differs.

Damage can hide the flag. The decoder cannot tell then, and gives `io.EOF`. That is so when the last page of the stream is damaged and has no flag. It is also so when bytes that belong to no page follow it, or a damaged page with another number. Such a page does not count in a later group without a FLAC stream, since the stream has to end before that group. A last page whose header gives a larger size than the rest of the file looks cut, so it gives `io.ErrUnexpectedEOF`. All of this only matters when the length in STREAMINFO does not decide.

RFC 9639 leaves it to the decoder what to do with a frame whose CRC does not match, so this error is a choice of its own. When silence for the last frame ends exactly at the length in STREAMINFO, the stream has all of its length and ends with `io.EOF`. The audio of that frame is still lost, so the samples do not match the MD5 in STREAMINFO. Damage in that frame can lead the decoding past the end of the file, so the error would otherwise depend on which byte is damaged. A cut last frame looks the same, so only `Stats` shows it. The `flac` tool goes by the number of samples too. It fails when there are fewer than STREAMINFO says, but it leaves a damaged last frame out. In three cases, an end inside a frame still counts as a cut:

- A whole frame ends at that length and part of another one follows, as when the file goes on with a second stream that is cut in its first frame. When the last frame of the first stream is damaged too, the decoder can miss that cut.
- The silence goes past that length, which is then wrong.
- The numbers have started again, so the length says nothing. A decoder from `OpenStream` cannot tell a repeat from another stream, so a repeat counts there too. A decoder from `Open` can, and ends such a stream with `io.EOF`.

### Positions

`Position`, `Len` and `Seek` count samples from the start of the stream, and a sample of every channel counts as one. The coded numbers of the frames decide the count. The decoder does not add up what it has decoded, so damage never moves a later sample. A stream that is joined midway starts at the index its first frame gives.

`internal/timeline` works out the positions from the frame headers. It reads no bytes, so the rules here and those for [gaps](#gaps) can be tested without a stream.

A coded number counts either samples or frames. A header that marks a variable block size counts samples. Any other header can count either, since old streams with a variable block size do not mark it. The first frames settle it:

- A number that grows by less than the block size of the frame before it counts frames, each as long as that one.
- A number that grows by exactly that block size counts samples, unless many frames are missing between the two. The decoder takes it to count samples. It settles on that only when STREAMINFO or the next frame says the same.

STREAMINFO alone cannot settle it, since its block sizes can be wrong. It only serves until frames do. A minimum block size below the maximum then means that the numbers count samples, as it does in libFLAC. `Open` decodes up to two more frames for this before it searches the file. When the first of several Ogg streams ends before that, its numbers count what STREAMINFO says. The frames of the next one do not change it. In a native file they can settle it, as they do while it plays. A seek goes back to what the numbers counted when the file was opened, so the audio plays the same again. A stream that cannot seek settles it while it plays, so `Position` can jump once near the start when frames are missing there.

The numbers can start again, as they do where one file follows another. The second file can have another block size, so the decoder settles again what its numbers count. A decoder from `Open` does so only after the end of the first stream, since the numbers can also go back at a [repeat or at foreign frames](#repeats-and-foreign-frames). `Open` can miss that end. The number 0 therefore counts as a start anywhere in the file, unless `Open` is sure of the end that it has found. That is so when the length in STREAMINFO confirms the end. It is also so when the headers of all frames have shown the end instead. Damage can hide the first page of the next Ogg stream, though. Its pages then look like more of the first stream. The number 0 still counts in such a file when a frame there has it and is not one that the first stream repeats. `Read` plays on into the second one, and `Position` starts again there. It says so where the [format](#format) changes.

A frame whose number is one above that of the frame before it lacks nothing before it, even when the block sizes suggest a gap.

### Gaps

A damaged frame leaves a gap between the whole frames around it. So do frames that are missing. The coded number of the next whole frame shows how long the gap is, and the decoder gives that many silent samples.

A header can be damaged although its CRC-8 matches, and its number can then claim a gap of years. A crafted file of a few bytes can claim the same. RFC 9639 forbids a decoder to take an excessive amount of resources for such a stream. So a gap gives silence only for what the stream shows of the missing frames:

- **Bytes:** damaged frames leave their bytes in the stream. The gap gives silence for all of its samples when there are at least half as many bytes as the missing frames would take. The frames around the gap show how many that is.
- **Headers:** quiet frames can be far smaller than the loud ones around them. When there are too few bytes, each damaged frame whose header is whole still counts once, wherever in the gap it is. Each counts for no more samples than a block of the maximum size in STREAMINFO. A maximum that is lower than the size of a whole block is wrong and limits nothing.
- **Neither:** frames can be missing without a trace. One gap gives silence for at most 5 seconds and at most 50 blocks of them, the limits of libFLAC. Where the numbers count frames, the blocks have the size that a number stands for, so a short last block does not lower the limit. One whole block always counts, even when it is longer than 5 seconds. A block of 65,535 samples at 8,000 Hz takes about 8.19 seconds, and libFLAC gives only the first 5. `Position` skips the rest.

The length in STREAMINFO extends none of these, since a crafted file can claim any length.

Before the first whole frame, a gap has two possible causes. Damage has destroyed the first frames, or the stream was joined midway. RFC 9639 lets the first sample number of an Ogg stream be above 0, so that a server can cast a live stream to clients that joined at different moments. The gap therefore gives silence for all of its samples or for none:

- No bytes come between the metadata and the first whole frame. The stream then starts at that frame, whatever its number is.
- Bytes come between the two. They give silence when they or the headers of damaged frames account for the gap, by the rules below. The first whole frame shows how many bytes a sample takes.

A stream that is joined midway can start with bytes too, so three more rules keep it from getting silence:

- **Damaged headers:** the first of them in the order of the numbers shows a frame that the stream has. Only the bytes before that frame count for earlier ones. From there on, the bytes account for all of the gap, or the frames that no header shows stay within the limit for frames that are missing without a trace. One block always does. Where the numbers count samples, that is one of the maximum size in STREAMINFO, or of the size of the first whole block when that is larger. Bytes and headers are not combined, since the frames with whole headers take some of the bytes. A damaged header can be wrong, so the next two rules hold for all bytes before the first whole frame.
- **The rest of a frame:** a stream can be joined inside a frame. As many bytes as the largest frame has therefore count for one frame only. STREAMINFO gives that size, but it can be too low. The rest of one frame would then account for minutes. The size therefore decides alone only when the part of the gap that nothing shows is at most 5 seconds and at most 50 blocks long. These blocks have the maximum size. When more is missing, the largest frame is at least an uncompressed one with the maximum block size. The same holds when STREAMINFO does not give the size. A wrong damaged header can split the gap, so the samples before and after the first one count together. Those that a header shows do not count. Nor do those after the first header when the bytes there account for all of them, even with an uncompressed frame as the largest one. Damaged frames without whole headers can then have too few bytes for the gap, which costs its silence. That is so when they are quiet or when the maximum block size is far too high. It is also so for a few blocks that last more than a second each. At 8,000 Hz and above, the streamable subset of RFC 9639 has no blocks that long. A few damaged frames can also come before a damaged header, with many frames missing without a trace after it. That looks like a wrong header that splits the gap. When the stream is joined inside its very first frame, the gap is that one frame, so it gives silence.
- **Quiet frames:** the first whole frame can be silence, which takes a few bytes. A missing sample therefore takes at least a quarter of the bytes that one takes in the largest frame.

A few damaged frames without a whole header can fall below that. A damaged header with a wrong low number can also move bytes to the few frames before it, so that too few are left for the others. In both cases, the stream starts at its first whole frame, with the right index.

In every gap, the headers of damaged frames count by their numbers, in whatever order they come. By RFC 9639, the coded number is the number of frames or samples before the frame, so no two frames share one. A header that comes again therefore shows nothing more, and samples that two damaged frames share count once. Only numbers below that of the next whole frame count. A wrong number counts for one frame at most and hides no other. The numbers are kept as ranges without holes. There are at most 256 of them. The samples that the numbers can stand for are kept in the same way, once with the size of each block in its header and once with no more than the maximum size. Frames that would need more do not count, so a crafted file cannot take more memory.

The order of the numbers shows where the damaged frames start before the first whole frame, and where they end after the last one. When a number is not above the one before it, one of the two can be wrong. The later header then takes the place of the one before it, as long as its number is above all others in order. With the numbers 8, 0 and 1, the 0 takes the place of the 8. Otherwise the later header stays out of the order. Two wrong high numbers in a row therefore keep out the lower ones after them. The gap at the start then has only its bytes to account for it, and the silence at the end can be up to 5 seconds or 50 blocks too long.

The gap starts at sample 0. A server that sends a file from the middle can put a seek table before the audio, with a point for the first frame. By RFC 9639, the offset of that point is 0 and the points are in order, so it is the first one. The gap then starts at its sample, unless a frame has a lower index. This holds in an Ogg file too, since the offset counts from the first frame and not from the start of the file. Without STREAMINFO, there is no gap. Nothing shows where damaged metadata ends, so no silence comes before the first whole frame after it. A wrong size can also end the metadata too early without an error. The rest of it then counts as damaged frames, so a stream that is joined midway gets silence in that case.

After the last whole frame, the headers of damaged frames are all that shows how long the gap is. Silence goes up to the last of them that is not too far away by the last two rules. `Read` therefore gives as many samples as `Len` says.

| Case | flac | libFLAC 1.5.0 |
| --- | --- | --- |
| Frames are damaged between two whole ones | Gives silence for those that their bytes or headers show, and for others up to the limits | Gives silence up to the limits |
| Frames are missing between two whole ones | Gives silence up to the limits | Gives silence up to the same limits |
| The first frames are damaged | Gives silence for all of them when the stream has STREAMINFO and their bytes or headers show them | Starts at the first whole frame |
| The first frames are missing, or the stream is joined midway | Starts at the first whole frame, unless the bytes or headers of damaged frames account for the whole gap | Starts at the first whole frame |
| The last frames are damaged or cut | Gives silence up to the last one whose header is whole, unless too many are missing before it | Leaves them out |
| A seek leads into a gap | Moves there, and `Read` gives the rest of the silence | Fails |

A last frame that was cut looks the same as one whose damage leads the decoding past the end of the stream. Both therefore give silence. So do damaged frames at the end of a stream that another one follows. Damaged frames after the end that the length in STREAMINFO confirms give none, since they belong to something else.

### Length

`Open` finds the last whole frame and takes the length from its number and block size. Silence for a damaged frame after it counts too, unless the length in STREAMINFO confirms the end before it. STREAMINFO also has a length, but it can be 0 or wrong, and it does not change when a file is cut.

Another stream can follow in the same file, as where one file was appended to another. `Len` and `Seek` then count the samples of the stream that the file starts with. STREAMINFO describes that stream alone, and libFLAC takes its length for that of the file too.

Another stream starts with a marker, which often survives when damage destroys the first frame after it. Once `Open` has found the last frame of the file, a marker between two frames therefore ends the stream as the end of the file does. `Open` mostly does not read the whole file, so it finds only the markers next to the frames that it looks at.

The numbers of the frames decide where a marker proves nothing:

- The STREAMINFO after it is the same as that of the stream itself. It is then a copy, as where a download has started again. FFmpeg also knows streams that hold such a copy between two frames, and calls it an inline header. Two streams that were encoded to a pipe can have the same STREAMINFO too, without a length or an MD5.
- It comes after a copy, or after another marker that proves nothing, and before the next whole frame. The metadata there can hold the marker of other data, such as a stream in an application block.
- The length in STREAMINFO ends at the last frame of the file. The file then mostly holds one stream, and libFLAC takes that length without looking for another. Only the look at every header, as described below, still counts a marker there.
- The stream goes on after it and ends at the length in STREAMINFO. The marker then belongs to foreign frames. libFLAC looks for no marker among the frames.
- It lies inside the pages of one Ogg stream. No other stream starts there. The pages reach up to the last intact one, since a damaged page can claim bytes that are not its own. They also end where the first page of the stream comes again.
- The stream has no STREAMINFO of its own, since it was joined midway.

The numbers in one stream only go up. `Open` therefore looks for a frame with a lower number than one before it:

- It checks every frame in the first 32 KiB and in the last 32 KiB. Between them, each step is a quarter of the distance to the nearer end. The last frame of the file comes last. When the length in STREAMINFO ends at that frame, the steps only grow.
- In an Ogg file, a video can take up those bytes. Every frame in the first 32 KiB and in the last 32 KiB of the audio counts there too, as far as the numbers and the size of the largest frame tell. Silent frames are tiny, so in a film that is silent throughout, these are its first and last minutes.
- It compares the indexes of the samples and the numbers. The blocks of another stream can have another size, so its index can go down where its number does not. Two headers in a row show what the numbers there count. The number can also go down where the index does not, when the other stream lacks its first frames.
- When an index goes down, it halves the bytes between the two places down to 32 KiB, or to 256 KiB in an Ogg file. It then checks every frame that is left, up to the one before the index goes down.
- A marker right before a frame that it checks counts as such a place too, whatever the number of that frame. Another stream can lack its first frames.
- A frame of another format ends the length there, since the length counts samples of one format.

A step takes at most a quarter of the bytes on either side. Without a video, that is about a quarter of the audio there too, so it cannot hold the end of the stream and everything that comes again. With a video, those bytes can hold most of the audio. The numbers at both ends of such a step mostly show it in one of these ways:

- The step takes at least as many samples as there are before it, or as there are left after it.
- It has less than half as many samples for each byte as the file before it or after it. Its frames alone cannot fill it either, even at the size of the largest frame so far. A loud part after a quiet one is no such step.

`Open` then searches the bytes of that step before it goes on. Each half of them is a step of its own. It needs no such search when the length in STREAMINFO ends at the last frame, nor when the numbers have already gone past that of the last frame. The second sign does not count when a half has about as many samples for each byte as the step itself, since both then have the same mix of video and audio. Mostly only the places where the mix changes are then searched to the end. That reads a few percent of a long film whose mix changes often. In a film with an even mix, no step looks like that at all, so the first look costs the same.

Another stream starts at that place for certain in these cases:

- A marker comes there, and STREAMINFO has no length.
- STREAMINFO has no length, the number is 0 after one above 0, and one of the first eight frames differs from that of the first stream. Only frames that start within 32 KiB count, since those further on can come from a third stream.
- The frame before ends at the length in STREAMINFO, and the stream has already had the frame that comes next. It needs none of the frames that it has lost at its start, nor one at or after that length. When the stream still lacks that frame, the one before it is a foreign one that ends there by chance.

When the numbers go up to the last frame of the file but past the length in STREAMINFO, that length is wrong or the last frames belong to another stream. In an Ogg file, the pages can show that those frames belong to the same stream, so the length is wrong. The first look jumps over most pages, and one of those can start another stream or end the first one. `Open` therefore reads every page up to the last frame first. In a native file, or when the pages do not show it, `Open` reads every header too, as described below.

`Open` checks the part before a place where another stream starts in the same way, since the stream can end with a repeat. Such a repeat goes back over more frames than come after it, so the shorter steps near the end do not pass over it. The part needs no second check when the length in STREAMINFO ends there. After four such places, `Open` reads every header instead, as described below. No other stream starts inside the pages of one Ogg stream.

#### Repeats and Foreign Frames

The numbers can also go down inside a damaged stream. It can repeat some of its own frames, or hold foreign ones, as where a disk has written part of another file into it. Another stream can also lack its first frames. A few frames do not tell these cases apart.

`Open` then reads every header once, up to where another stream starts for certain. That takes as long as reading the file, but only a damaged file or one with a wrong length needs it. So does a stream that starts again, when its length is not known to be right. `Open` decodes only the frames whose number does not go on from the one before. The headers give stretches of frames in which the numbers go on. A marker also ends a stretch. Each stretch is compared with those before it:

| Case | Meaning |
| --- | --- |
| It shares numbers with an earlier stretch, and the first eight of those frames are the same in both | Both have the same origin |
| One of the eight differs | The two have different origins |
| It shares no numbers with any, it goes on from an earlier stretch, and enough bytes lie between the two | Both have the same origin |
| None of these | The numbers have jumped, and the stretch has an origin of its own |

A repeated frame has the same header and the same CRC-16 again, so a frame that differs comes from elsewhere. Eight frames of the usual size cover 0.7 seconds of audio. Damage can have left none of the eight in one of the two stretches. `Open` then compares the next eight whole frames of that one. They only count when they are the same. Foreign frames can have followed the damage, so a difference proves nothing there.

Two streams can share their first frames, as where both start with the same music. They can also both be silent. The same frames prove less in these cases, so more of them have to be the same:

- When the first eight are silent, or when the stretch starts with the number 0, the last eight of the shared numbers count too. Damage can have left none of them in one of the two. `Open` then starts further back, twice as far each time.
- Once the number 0 has come again, the last eight count for every later stretch too. Each of the two streams can go on there without its first frames. Its stretch then does not start with the number 0.
- When those are the same too, the next stretch of that origin is compared as well, unless another one shares the same numbers and more. A stream that starts again has all of its frames once more, so none of them can differ.
- Such frames can be the same in the first stream and in an origin that differs from that stream. The two origins stay apart.
- Audio in the first eight is enough when the stretch ends at the length in STREAMINFO and the earlier one is of the first stream. That length belongs to the first stream, so it proves nothing beside a stretch of another origin.

Only the bytes of the FLAC stream itself count in all of these rules. In an Ogg file, the headers of the pages and the pages of a video beside the audio do not. The decoder keeps two offsets for that, one in the file and one in the FLAC stream.

Damaged frames leave their bytes in the file, and foreign ones can take their place. Numbers that jump to those of another file have few bytes between them. The bytes between two stretches are therefore enough when they hold at least half of the missing frames. Each counts as large as the mean frame of the stretch that has the smaller ones. A stretch of a single frame after the gap does not show that size. Bytes with frames that the origin has already do not count. Nor do those in which the stream goes on after foreign frames. Before a marker, bytes with any other frames do not count either. One frame can be gone without a trace. When the numbers go on from stretches of different origins, the last of those stretches counts. Right after a marker, a stretch can go past the length in STREAMINFO as in the last case below. It then has an origin of its own, although its numbers can go on from an earlier one. Another stream that lacks its first frames starts there.

Foreign frames can have another block size. Numbers that count frames are therefore taken in the blocks of the first stream. Numbers that count samples never go on from those that count frames. Where the numbers count frames, only the last block of a stream is shorter than the others. When they go on right after a shorter block with others of its size, that block starts the next stretch. It stays when it ends at the length in STREAMINFO, since it can then be the last one of the stream.

A stretch after a jump can be the stream itself, which lacks a part there. It is none of the stream's in these cases:

- One of its frames differs from one that the stream had before the jump.
- Another stream has gone past the end of the first one before it.
- The stream later comes back from below the jump, and gets at least as far as it was before the jump.
- An earlier origin other than the stream goes on after it.
- It goes past the length in STREAMINFO, and the first stream ends before that length.

The last case does not count when the file starts with another number than 0 and the origin of the stretch takes at least four times as many bytes as all that comes before it. The file then seems to start with foreign frames.

A repeat can also go over a jump. The numbers then jump to the same frames again, which shows nothing new.

The length is the highest end that the stream has, unless a stretch ends at the length in STREAMINFO. RFC 9639 defines that length as the number of samples in the stream, and libFLAC takes it as it is. The silence for damaged frames after a stretch can also lead up to it. The length proves nothing when the numbers go on right after it, or when they count something else than those of the first stretch.

Foreign frames and other streams can end at that length too. The last stretch there that is not known to be foreign therefore counts. When there is none, a foreign one counts in these cases:

- The stretches before it lack its first frame. Another stream mostly starts with numbers that the first one has had. Frames that the stream has lost at its start are not lacking. A gap before the first frame counts as that when it is within the [limits](#gaps) for frames that are missing without a trace, or when `Read` gives silence for it. When the seek table names a sample for the first frame, the gap starts there. The samples before it are lacking too, unless that gap counts as lost. After a longer gap, the first frames can be foreign ones.
- Its origin takes at least four times as many bytes as the frames with the same numbers from the origins before it. A frame that repeats counts once. Those frames are then the foreign ones, and the stream itself only looks foreign.
- The numbers of the first stream go past the length, and the origin starts in the second half of the stream. Foreign frames with the next numbers have then come right after those of the stream, and look like a part of it.

The numbers of another stream can go on right after that end. A marker between the two then shows that the stream ends there. No foreign stretch counts when its origin starts after a marker with the number 0, since it is then one of another stream. The marker proves nothing when the stream itself goes on between it and that stretch. It then belongs to foreign frames.

`Open` stops at a stretch that ends at that length when the frame after it starts another stream. It first compares the stretch with those before it. It goes on when the stretch is foreign and one of these holds:

- The stretch does not count by the rules above.
- The stretches before it lack the next frame too. After a marker, that frame must also go on from an earlier stretch, since another stream can start there without its first frames.

When no stretch of the stream ends at the length in STREAMINFO, that length is wrong or unknown, or the stream is cut. A marker or the number 0 can then end the stream too. These rules find the end:

- Another stream starts after a marker or with the number 0, unless the first one goes on after that place or starts again there.
- When the first stream ends before that length, frames that go past it belong to another one, as described above for a jump. The length is wrong instead when their origin starts in the pages of the same Ogg stream and none of the other cases above speaks against it.
- The length is also wrong when the numbers of the first stream itself go past it.

No other decoder in the [references](references.md) ends a stream because a number is 0 again, and RFC 9639 does not say what such a frame means. The audio therefore decides. The first stream has started again when a later stretch starts with the number 0 and has its frames. They have to be more than silence, and no marker of another stream can come right before them. No frames that the stream can only have jumped to can come between that place and the stretch either, since they can be those of another stream that lacks its start. A download that broke off gives such a file. Its longest run is then the stream.

Otherwise the first stream has come to some number at that place. It can have jumped there over a part that the file lacks. The first of its later stretches that gets past this number decides, and only the origins that the stream has had by then count:

| Start of the stretch | Meaning |
| --- | --- |
| It has the number 0 | The stream does not go on. The stretch is silent as far as the two can be compared, or it comes after the marker of another stream or after frames that the stream can only have jumped to |
| It has the next number, or one that the stream has had | The stream goes on |
| It comes after a gap | The stream goes on when foreign frames have only taken the place of the missing ones |

Foreign frames have not only taken that place in these cases:

- They take more than twice as many bytes as the missing frames would.
- Another marker comes right before the stretch.

This needs no second look at every header. Only when the headers do not tell all stretches apart does `Open` start the search again, as if STREAMINFO had no length. That can need a second look at every header.

libFLAC takes a length that STREAMINFO lacks from the last frame of the file, which comes too early when the file ends with a repeat.

`Open` tells 256 stretches apart. To find them, it passes at most 4096 places where the numbers do not go on, and decodes one or two frames at each. To find their origins, it compares the frames of at most 120 pairs. Most stretches in a damaged file share no numbers, so they need no comparison. When STREAMINFO has no length, each stretch that starts with the number 0 takes one more comparison with the first stream. It goes no further than 32 KiB in the file past the start of that stretch, so fewer frames count when a video lies beside them. A search for a frame can go over a long gap each time. The comparisons therefore stop once `Open` has done too much work. The limit is four units for each byte in the file, and about 16 million more. It covers the whole file, since one search can go over a video that is far longer than the audio. A source can give a size that is far too large, such as an `io.SectionReader` over a file of unknown size. The search for the last frame mostly meets the end of the file. The limit then goes by the real size. Each of these is one unit:

- A byte that the decoder has used.
- Any other byte of an Ogg file that the reader has gone over, such as the pages of a video.
- A byte of a frame that has failed. The search goes on one byte later, so the same bytes come again.
- Eight samples to decode. A frame of a few bytes can hold half a million of them.

The limit of 120 pairs and the limit of the work start again once `Open` has taken another stream out. Beyond these limits, the numbers are no guide. When STREAMINFO has no length, another stream can still start among the stretches that are told apart, and the first one ends there. Otherwise the last stretch goes up to the end of the file, even when its own frames are foreign. It goes up to the length in STREAMINFO instead when the first look has found a frame that ends there. Without the limits, a crafted file could cost many decodes for every frame.

The first look at a few frames has the same limit for itself. It checks every frame near both ends of the file and near a place where the numbers go down. A false header before each of them can cost the decode of a long frame. When the look comes to the limit, `Open` reads every header instead.

#### Limits of the Length

The few frames that `Open` checks first can miss another stream that takes less than a quarter of the bytes for a sample, such as silence after music. They can also miss a short part in another format when the first format comes back after it. The length then comes from the last frame of the file. So it does when the other stream lacks its marker and its first frames, and its numbers go on above those of the first one. The two then look like one stream with a gap.

The length ends too early in these cases when STREAMINFO has none. They look the same as the start of another stream:

- Damage has changed the STREAMINFO in a copy of the start.
- Foreign frames start at 0 or follow a marker.

It can also end too early in these cases when STREAMINFO has no right length:

- The stream starts again, and both runs have only silence in the frames that are compared.
- The stream starts again, and one of the last eight frames that both runs have is foreign.
- The stream lacks a part with nothing left of its bytes. It then starts again and ends inside that part. The frames after the part look foreign.
- The file starts with foreign frames, and the whole stream follows them.
- Foreign frames start at 0 or follow a marker, and the stream lacks some frames after them. The foreign ones take more than twice the bytes of the missing ones, or another marker comes right after them.
- Foreign frames go on from the numbers of the stream, or the numbers of the stream go on from theirs. The frames that come later then look foreign.
- The stream lacks some frames with nothing left of their bytes, and the file ends with frames that have numbers in that gap. They can be foreign or a repeat that stops there.
- The length in STREAMINFO is too low, and the stream lacks some frames before it with nothing left of their bytes. The frames after them look like those of another stream, so the length ends at the gap. A foreign marker before that length does the same.
- The length in STREAMINFO is too low, and frames are missing right after it. Nothing then shows that the length is wrong, since the stream ends exactly there. libFLAC takes that length too.
- The length in STREAMINFO is too low, and a repeat or foreign frames end there by chance.

The length is too long in these cases:

- The file ends with foreign frames that have higher numbers, or the stream goes back after them and does not get as far as before. It looks the same as a stream that lacks a part. The length is right when STREAMINFO has the right one and those frames go past it.
- The first stream ends inside the start that another one shares with it. It looks the same as a stream that has started again.
- The other stream shares more than silence with the start of the first one, and it lacks its first frame.
- The marker of the other stream proves nothing, and the two have no whole frame with the same number. The length is then that of the longer stream.
- The other stream lacks a part with nothing left of its bytes. Its frames before that part then look like foreign ones that took the place of frames of the first stream.
- The stream is cut, and a few frames of a third one lie inside the stream that follows. Their numbers go on from those of the first one, so they look like its next frames.

In an Ogg file without a length in STREAMINFO, a video can still hide the end of the stream from the first look. Several runs of the video then make a step over that end look like any other. The length is too short when a repeat follows the end, and too long when another stream does.

A right length in STREAMINFO does not help in these cases:

- The stream is cut, and another one that has exactly that length follows without a marker or without its first frame. The length is then that of the other stream when that one takes at least four times as many bytes as the frames of the first one with the same numbers.
- The stream is cut, and the frames of another one have higher numbers that do not go past that length. The two then look like one stream. A marker between them helps only when those numbers leave a gap and end before that length. `Open` can also miss it.
- The stream lacks some frames with nothing left of their bytes and is cut, and frames of another one go past that length without a marker. Everything after the gap then looks like foreign frames in the place of the missing ones.
- The stream lacks its first frame and is cut, and frames of another one go past that length. They take at least four times as many bytes, so they look like the stream after some foreign frames.
- The stream is cut, and foreign frames lie between its end and another stream whose numbers go on a little above that end. The foreign frames then seem to have taken the place of missing ones.
- Foreign frames have numbers that the stream has had, and the stream goes on right from theirs. Its frames then look like more of the foreign ones, unless both together take at least four times as many bytes as the ones that the stream has had. The length ends before them, unless `Open` misses the foreign ones.
- The stream is cut, and the numbers of another one go on right from its end and past that length. The two then look like one stream, and that length looks wrong. A first page between them in an Ogg file does not help, since the stream itself can go on after it.
- Foreign frames go on from exactly that length without a marker. The length in STREAMINFO then looks wrong, and theirs counts.
- The stream lacks some frames with nothing left of their bytes, and another one that has exactly that length follows without a marker. The first frame of the other one is in that gap. The length is right, but the stream seems to end after the other one. A seek can then lead into the other one.
- The file starts with foreign frames, and a marker and the whole stream follow them. That looks the same as a cut stream before another one that has exactly that length. The length then ends at the marker.
- Foreign frames after a marker start at 0, and the numbers of the stream go on from theirs. Both then look like another stream, and the length ends at the marker.
- Foreign frames after a marker go on from the numbers of the stream, and the stream then goes back to numbers that they have had. Its frames look foreign when they take less than four times as many bytes as the foreign ones with the same numbers. The length then ends after the foreign frames, unless `Open` misses them.
- Foreign frames end at that length by chance, and the stream goes back after them to frames that it has had. The length is right, but the stream seems to end after the foreign frames. A seek to a frame that comes later then gives silence.
- The stream is cut, and foreign frames inside it end at that length by chance. The length can then be too long.

The length can be wrong in both directions when the stream lacks a part with nothing left of its bytes and the file also holds foreign frames. Nothing then tells for certain whether the numbers jump to frames of the stream.

A stream that cannot seek has no known length, so `Len` reports false.

### Seeking

A seek narrows down which part of the file holds the sample. It starts with the part of the audio before or after the frame that the decoder stands on, so a short skip mostly needs no search. A skip forward then goes on from that frame without a move in the file. Each probe then decodes the first whole frame after an offset, and the index of that frame rules out the bytes before it or after it. The decoder relies only on frames that it has decoded.

- A probe estimates the offset of the sample, as if each sample in the part that is left took the same number of bytes. It looks a little before the estimate, so that the frame it finds mostly starts before the sample.
- With a seek table, the first probe estimates between the two points around the sample. It looks no further back than the first of them. Tables can be wrong, so in a seek a table never does more than save probes. In an Ogg file a seek does not use the table, since its offsets are those of a native stream.
- Two probes in a row can each rule out less than a quarter of the bytes. The next one then looks up to twice as far ahead, which mostly passes the sample. Those after it look in the middle until one rules out more.
- Every probe rules out bytes, so a seek ends even when the numbers of the frames make no sense.
- A probe reads no further than the part that is left. Data after the last frame, such as the zeros of a download that never finished, is searched when the file opens. A seek into the audio then leaves it out.

The decoder then decodes from the last frame known to start before the sample, and leaves out what comes before the sample. A seek into a gap therefore gives the same silence as a decode from the start.

In a damaged stream that repeats some of its frames, an index has more than one place. A seek can find any of them. The frame that the decoder stands on is no guide once the decoder has passed such a repeat. A seek then starts with the whole of the audio.

When another stream follows in the file, a seek stays in the first one. The same index can come again in the other stream, and the search leaves those bytes out.

Foreign frames inside the stream can have another block size. Up to the end of the stream, a decoder from `Open` therefore goes on counting as it did when it opened the file. One from `OpenStream` does not know that end, so it counts what the last frames show.

#### Seeking Around Foreign Frames

The search relies on numbers that go up, and foreign frames break that. RFC 9639 asks decoders to check that a coded number is within bounds and does not contradict the others that a seek relies on. These signs show a seek that something is wrong:

- The index of a probe is not between those of the two places around it.
- The numbers go back between the start of the last part of the search and the sample.
- They go ahead there, and fewer than half of the bytes are left that the missing frames would take. Each counts as large as the smaller of the two frames around them. As in the length, only the bytes of the FLAC stream itself count. One frame can be gone without a trace.
- The frame with the sample has another block size than the stream, although its numbers count frames and it is not the last one.

The decoder then goes through every header once, as `Open` does for a [length that the numbers leave open](#repeats-and-foreign-frames), and starts the search again. It goes up to the end that `Open` has found, whatever looks like the start of another stream before it. This takes as long as reading the file. It keeps the stretches that it finds, and so does `Open` when it has gone through the headers already. Later seeks need no second look. A file whose frames were damaged in place needs none at all, since their bytes are still there.

In one stretch the numbers only go up, so each search keeps to one stretch. More than one can hold the sample:

1. Stretches with the origin that the stream starts or ends with come first.
2. The others come next, those of the origin with the most bytes first. They can be foreign, but `Read` gives them too.
3. Those of an origin with a frame that differs from one of the first origin come last.

The first of several equal ones counts, which is the one that `Read` comes to first. When none holds the sample, the seek goes to the stretch with the next higher index. It starts at the last whole frame before that stretch, so `Read` gives the same silence as in a decode from the start. When the file has more stretches than are told apart, the search covers the whole file for the samples that the known ones do not hold.

A stream can start midway, and foreign frames inside it can then have lower numbers than its first frame. The stream has nothing there, so a seek below its first index leads to its start. The first frames can also be the foreign ones. Foreign frames take fewer bytes than the stream around them. Lower numbers than the first one therefore count only when their origin takes at least as many bytes as the first origin.

`Open` can miss a short part in [another format](#limits-of-the-length) inside the stream. A seek to a sample after that part goes on past it as `Read` does, up to the end that `Open` has found. The stream has to go on within 16 MiB. All such parts together may take only so much work, since a few bytes can hold thousands of samples. A seek goes past at most 128 of them. The numbers have to run on through the part, or the bytes in between have to be enough for the frames that the stream lacks there. From there, the seek searches for the sample as any other does, and the numbers must not jump on the way. The block that the seek ends in must have the size of the others. When the seek does not find the sample that way, it stops right before the part. The next `Read` then gives `ErrFormatChanged`. A seek in libFLAC also takes the frame that holds the sample, whatever format comes before it. A part that no frame of the stream follows ends the stream.

`Read` still plays foreign frames where they are in the file, as libFLAC does. Nothing tells for certain that they are foreign.

libFLAC gives an error when the bounds of a seek contradict each other. A frame that ends past the upper bound makes it look further back. It does not look for the reason.

These cases are left:

- A seek can lead into foreign frames when it shows none of the signs. `Open` has then not come across those frames, and they have the index that the seek looks for. The search has to start right among them.
- Where the length is wrong or [not certain](#limits-of-the-length), a seek can take foreign frames for those of the stream as well.

A seek to `Len` moves to the end. When another stream follows, `Read` then goes on with it as in a decode from the start. When the file ends with a repeat that stops before the last frame of the stream, `Read` gives the repeated frames. A seek that fails or is canceled leaves the decoder where it was. The seek decodes into samples of its own for that, so those that `Read` has yet to give are still there.

### Work on Failed Frames

A frame that fails costs its decoding, and the search for the next header goes on one byte later. In damaged audio that is rare. A crafted stream can hold a header every few bytes, each leading to a long decode of the same bytes. One `Read` would then take minutes for a file of a few megabytes.

The decoder counts the work on failed frames in bytes read and samples decoded. Bytes that it moves past and frames that decode make up for that work. The first 16 million units cost nothing, which real damage does not reach. Above that, the decoder passes over bytes without looking for a header until they have made up for the work. The metadata of a stream that follows can be among them, and `StreamInfo` then stays that of the stream before. The time a stream takes is then in proportion to its size. The count starts again with every move in a file. Work in one part of the file then never costs a frame in another.

### Buffering

The buffer is a `bytes.Buffer` that holds the bytes from the start of the current frame. A read asks for at most 32 KiB, or for as many bytes as the buffer holds when that is more. A long frame then takes few reads, and a seek reads little that it does not use. The buffer moves its bytes to the front when they and the next read fill at most half of it, and doubles otherwise. The cost of moving stays in proportion to the bytes read. A buffer above 8 MiB is given up once its bytes are used, since only damage grows one that far. An Ogg file has a second buffer of 64 KiB before it, which holds the page that is being read.

`metadata.Read` needs only the start of an Ogg file, and most blocks lie in small pages. Its buffer for the pages therefore starts at 16 KiB, which holds the 8 KiB of padding that the `flac` tool writes by default. The first page that does not fit makes it 64 KiB, which holds any page. A file with a large picture then costs one more read and 16 KiB more. When the picture lies in small pages, the reads stay at 16 KiB. The others save 48 KiB each, which counts for a program that scans many files.

A list of runs tells where in the file the bytes in the buffer are. Bytes that lie next to each other are one run, so a native file has one. An Ogg file has one for each page.

Damage can make a frame look endless. The decoder gives a frame up once it holds 16 MiB, the largest frame size that STREAMINFO can state. It also does so once the frame goes on over 65,536 pages, since a crafted file can put one byte in each. The samples of a frame take at most 4 MiB, which is 65,535 samples of 8 channels. A decoder that has moved with `Seek` holds those of two frames. Silence is only a count. Once the first frames have sized both, decoding allocates nothing.

## Performance

Measured with `task bench` on an AMD Ryzen 9 7950X. The files are the fixtures of the tests, which hold up to 0.5 s of a chord or a sawtooth wave with a little noise. `flac --best` encoded them. Each figure includes opening the stream.

| Decoding a whole stream | Times faster than real time |
| --- | --- |
| 16-bit stereo at 44.1 kHz | About 2,300 |
| The same audio in Ogg | About 2,100 to 2,200, depending on the size of the pages |
| 16-bit stereo at 44.1 kHz, predicted from 32 samples | About 1,200 |
| 24-bit stereo at 96 kHz | About 1,070 |
| 32-bit stereo at 48 kHz | About 1,650 |
| 16-bit audio with 6 channels at 48 kHz | About 650 |

Seeks are measured in a built file of 28 minutes whose quiet and loud parts take very different numbers of bytes. Each time includes decoding the frame there.

| Seek | Time | Bytes read |
| --- | --- | --- |
| 10 seconds ahead | About 0.30 ms | About 125 KB |
| 11 minutes ahead | About 0.32 ms | About 200 KB |
| 10 seconds ahead, with a seek table | About 0.25 ms | About 94 KB |
| 11 minutes ahead, with a seek table | About 0.23 ms | About 89 KB |

## Conformance

`internal/conformance` lists the files of the FLAC decoder testbench and fetches them. Its test decodes each one, compares the MD5 of the samples and checks the length and seeks. It does the same with each file put into Ogg. [Conformance](conformance.md) describes the measurement and has the results.
