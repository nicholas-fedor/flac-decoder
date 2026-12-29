<!-- markdownlint-disable MD033 MD041 -->
<div align="center">

<img src=".github/assets/logo.svg" alt="flac-decoder logo" width="160">

# flac-decoder

[![Go Reference](https://pkg.go.dev/badge/github.com/nicholas-fedor/flac-decoder.svg)](https://pkg.go.dev/github.com/nicholas-fedor/flac-decoder)
[![Coverage](https://codecov.io/gh/nicholas-fedor/flac-decoder/graph/badge.svg)](https://codecov.io/gh/nicholas-fedor/flac-decoder)
[![License](https://img.shields.io/github/license/nicholas-fedor/flac-decoder)](LICENSE)

A pure-Go decoder for FLAC, the Free Lossless Audio Codec.

</div>

## Features

- Lossless output at every bit depth. Every valid file of the IETF's testbench decodes bit for bit ([Conformance](docs/conformance.md))
- Up to 8 channels
- Native FLAC and Ogg FLAC, told apart on their own
- Sample-exact seeking, with or without a seek table
- Recovery from corrupt data, with damage statistics
- Tolerance for streams with wrong or missing metadata
- Tags, pictures and cue sheets, read without decoding audio
- No cgo, assembly or dependencies beyond the standard library
- No allocations per frame
- Decoding of CD-quality stereo at about 2,300× real time ([Performance](docs/design.md#performance))

## Supported Formats

| Property | Range |
| --- | --- |
| Bit depth | 4 to 32 bits |
| Channels | 1 to 8 |
| Sample rate | 1 Hz to 1,048,575 Hz |
| Block size | Up to 65,535 samples, fixed or variable |
| Prediction | Fixed orders 0 to 4 and linear orders 1 to 32 |
| Container | Native FLAC and Ogg |

These are the full ranges of the format, so streams outside its streamable subset decode too.

The sample rate, channels or bit depth can change midway. `Read` tells you where they do, and then [goes on](#handling-a-change-of-format).

An Ogg file can hold several streams, such as the audio and the video of a film. The first FLAC stream in it is the one that plays.

## Usage

### Prerequisites

- Requires Go 1.27+.

### Installation

To add the module:

```sh
go get github.com/nicholas-fedor/flac-decoder
```

Add the following import:

```go
import "github.com/nicholas-fedor/flac-decoder"
```

> [!NOTE]
> The import path ends in `flac-decoder`, but the package is named `flac`.

### Decoding a Stream

`flac.OpenStream` decodes from any `io.Reader`, such as an HTTP response body. `Read` fills the buffer and returns a bare `io.EOF` after the last sample. In this example, `play` stands in for your audio output.

```go
decoder, err := flac.OpenStream(ctx, response.Body)
if err != nil {
    return err
}

buffer := make([]int32, 4096*decoder.Info().Channels)

for {
    read, err := decoder.Read(buffer)
    play(buffer[:read])

    if errors.Is(err, io.EOF) {
        return nil
    }

    if err != nil {
        return err
    }
}
```

Samples are interleaved `int32` values:

- Each group holds one value per channel, in the stream's channel order.
- `Read` only returns whole groups, so the buffer needs room for at least one. A smaller one gives `io.ErrShortBuffer`.
- Values keep the stream's bit depth. 16-bit audio runs from -32,768 to 32,767.

A stream that ends inside a frame, or before the length in its STREAMINFO, gives `io.ErrUnexpectedEOF` in place of `io.EOF`. You still get everything before the cut. When silence for a damaged or cut last frame completes that length, the stream ends with `io.EOF`. The audio of that frame is lost, and only `Stats` shows it. The length says nothing once the numbers of the frames have started again, as where another stream follows. An end inside a frame then always gives `io.ErrUnexpectedEOF`. Without that length, a native stream that was cut between two frames looks complete and gives `io.EOF`.

An Ogg stream with audio also marks its last page. The decoder goes by that when the length says nothing or is too low. A stream without that page, or cut inside it, then gives `io.ErrUnexpectedEOF`. A web radio that breaks off ends this way. The stream gives `io.EOF` when damage to that page or other bytes after it can hide the mark. Damage that makes the page seem longer than the file looks like a cut.

You can join a stream midway, such as a web radio. It then starts at its first whole frame, and `Position` gives the index of that. When you join inside the very first frame, the stream starts at sample 0 instead, with silence for that frame.

`StreamInfo` gives the STREAMINFO of the stream, when it has one. For a stream that cannot seek, that is the only source of a length:

```go
if info, ok := decoder.StreamInfo(); ok && info.Samples > 0 {
    showLength(info.Samples, decoder.Info().SampleRate)
}
```

The stream only declares these values, so they can be wrong. `Info` gives the format that the audio really has.

The decoder does not close the reader you pass it.

### Handling a Change of Format

A stream can change its sample rate, channels or bit depth. A web radio can do so between two songs, for example. `Read` then returns `flac.ErrFormatChanged` once, after the last sample of the old format. From there on, `Info` describes the new one and `Read` gives its samples. In this example, `openOutput` sets up your audio output for a format:

```go
if errors.Is(err, flac.ErrFormatChanged) {
    openOutput(decoder.Info())

    continue
}
```

Put this before the check for other errors. A program that plays only one format can stop there instead, as at `io.EOF`.

`Position` starts again when another stream follows. `Len` and `Seek` count the samples up to the first change, and a seek goes back to the first format. `StreamInfo` gives the STREAMINFO that comes with the new samples, if there is one.

### Decoding a File

`flac.Open` takes an `io.ReadSeeker`, such as an `*os.File`. It also reports the length in samples and supports seeking. Lengths and positions count each group of channels as one sample.

```go
decoder, err := flac.Open(ctx, file)
if err != nil {
    return err
}

length, _ := decoder.Len() // Always known for a decoder from flac.Open.

err = decoder.Seek(ctx, length/2)
if err != nil {
    return err
}
```

Seeks land on the exact sample, with or without a seek table. The length comes from the audio itself, so it is right even when the metadata is not.

### Handling Damage

Damage never ends a stream. Frames are numbered, so the whole ones show where others are damaged or missing. Those become silence of the same length, and the audio after them stays in time. `Stats` says what the damage cost:

```go
stats := decoder.Stats()

if stats.Silenced > 0 {
    log.Printf("%d of %d samples were damaged", stats.Silenced, decoder.Position())
}
```

- `Frames` counts the frames decoded.
- `Resyncs` counts the times the decoder passed over bytes to find the next frame.
- `Silenced` counts the samples replaced by silence, with each group of channels as one.

Some gaps give less silence or none:

- Frames that are missing without a trace give at most 5 seconds and at most 50 blocks of silence. One whole block always counts, even when it is longer than 5 seconds. After a longer gap, `Position` jumps ahead.
- Before the first whole frame, damaged frames give silence when the stream has STREAMINFO and their bytes or headers account for the whole gap. The stream otherwise starts at that frame.
- After the last whole frame, only damaged frames with a whole header give silence. Nothing shows how many others are missing.

### Converting Samples

Many audio APIs expect floating-point PCM. This function scales each value by the stream's bit depth, so that full scale is ±1.

```go
// toFloat32 appends samples of the given bit depth to pcm as floating-point values.
func toFloat32(pcm []float32, samples []int32, bitDepth int) []float32 {
    fullScale := float32(int64(1) << (bitDepth - 1))

    for _, sample := range samples {
        pcm = append(pcm, float32(sample)/fullScale)
    }

    return pcm
}
```

### Reading Tags and Pictures

`metadata.Read` reads the metadata at the start of a stream without decoding any audio. Name the block types you need, and it steps over the others. With an `*os.File` it seeks past them, so reading the tags never loads the pictures. Ogg files work the same way, except that it reads past the pictures.

```go
import "github.com/nicholas-fedor/flac-decoder/metadata"
```

```go
blocks, err := metadata.Read(file, metadata.TypeVorbisComment, metadata.TypePicture)
if err != nil {
    return err
}

title := blocks.VorbisComment.Get("TITLE")
artists := blocks.VorbisComment.Values("ARTIST")

for _, picture := range blocks.Pictures {
    if picture.Type == metadata.PictureFrontCover {
        show(picture.MediaType, picture.Data)
    }
}
```

- `Get` returns the first value of a tag, and `Values` returns all of them. Both match names in any case.
- `Fields` holds every tag in the order of the file.
- With no types named, `Read` reads every block.
- A damaged block does not cost the others. `Malformed` lists the types of the blocks left out.

## API

| Method | Does |
| --- | --- |
| `Info` | Returns the sample rate, channel count and bit depth |
| `Read` | Decodes the next samples into a buffer |
| `Len` | Returns the length in samples, for a decoder from `flac.Open` |
| `Seek` | Moves to any sample, for a decoder from `flac.Open` |
| `Position` | Returns the index of the next sample `Read` returns |
| `Stats` | Returns the frame count and counts of the damage the decoder recovered from |

Besides errors from the reader and the context, the package returns these sentinel errors. Check for them with `errors.Is`, since `Seek` wraps `ErrOutOfRange`.

| Error | Returned when |
| --- | --- |
| `ErrNoStream` | `Open` or `OpenStream` finds no FLAC stream |
| `ErrNotSeekable` | `Seek` is called on a decoder from `flac.OpenStream` |
| `ErrOutOfRange` | `Seek` is given a sample below 0 or above `Len` |

## Packages

| Package | Contents |
| --- | --- |
| [flac](https://pkg.go.dev/github.com/nicholas-fedor/flac-decoder) | The decoder (`Open`, `OpenStream` and `Decoder`) |
| [frame](https://pkg.go.dev/github.com/nicholas-fedor/flac-decoder/frame) | Header parsing (`Parse` and `Header`) and finding frames (`Find` and `Size`) |
| [metadata](https://pkg.go.dev/github.com/nicholas-fedor/flac-decoder/metadata) | Every metadata block the format defines (`Read` and `Blocks`), including STREAMINFO, the seek table, Vorbis comments, pictures and cue sheets |

`frame` and `metadata` don't import the decoder. Use them on their own to read a stream's format, length, tags or pictures without decoding any audio.

## Out of Scope

- Encoding audio or writing metadata
- Resampling
- Demuxing MP4 or Matroska

## Versioning

Releases follow [Semantic Versioning](https://semver.org).

## Documentation

- [Conformance](docs/conformance.md) has the results on the IETF's test files.
- [References](docs/references.md) lists the documents, decoders and test files the code draws on.
- [Provenance](docs/provenance.md) gives the source of each part of the code.
- [Design](docs/design.md) explains how the decoder is built and why.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) covers setup, testing and the rules for changes.

## License

flac-decoder is licensed under the [Apache License 2.0](LICENSE).
