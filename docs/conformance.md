# Conformance

The decoder is measured against the FLAC decoder testbench of the IETF's cellar working group, which wrote RFC 9639. Each file is decoded and its samples are compared with the MD5 of the audio that the encoder took in.

## Contents

- [Contents](#contents)
- [Files](#files)
- [Fetching the Files](#fetching-the-files)
- [Measurement](#measurement)
  - [Files Without an MD5](#files-without-an-md5)
  - [Files That Change Their Format](#files-that-change-their-format)
  - [Files in Ogg](#files-in-ogg)
- [Results](#results)

## Files

The testbench holds 86 files in three groups. `subset` has 64 files that any user might play. `uncommon` has 11 valid files that are rare, such as 32-bit audio. `faulty` has 11 files with wrong or missing metadata, or with a block size that the format forbids. The format leaves it to the decoder what to do with invalid files. This one plays what it can.

The files take up about 296 MB, so they are not committed. The package `internal/conformance` lists each one with its SHA-256, as of commit `aa7b0c6` of the testbench.

## Fetching the Files

`task test` fills the cache first, then runs the tests with `FLAC_DECODER_CONFORMANCE` naming it. The cache defaults to `$XDG_CACHE_HOME/flac-decoder/conformance`, and `FLAC_DECODER_CONFORMANCE` moves it. To fill a cache by hand:

```sh
go run ./internal/conformance/fetch -dir DIR
```

The fetch checks the SHA-256 of each file before the file enters the cache. A complete cache needs no network. Without `FLAC_DECODER_CONFORMANCE`, the conformance test skips. With it, a missing file fails the test.

## Measurement

FLAC is lossless, so a file either matches or it does not. The MD5 is taken over the interleaved samples, each stored in the fewest whole bytes with the lowest byte first. STREAMINFO holds the MD5 that the encoder computed. A file is exact when the MD5 of the decoded samples is the same.

The test decodes every file as a stream for this. It then opens the file with `Open` and checks that `Len` is where a decode ends. It also seeks to places across the whole file and compares the samples there with those of the decode.

### Files Without an MD5

`uncommon` 01 to 04, `uncommon` 10 and 11, and `faulty` 06 hold no MD5. The package lists one for each, taken over the samples that libFLAC 1.5.0 decodes from the file.

### Files That Change Their Format

`uncommon` 01 to 04 change their sample rate, channels or bit depth midway. The decoder ends a stream where that happens. The test cuts these files where the format changes and decodes each run of frames on its own, so every frame is measured. A run after the first starts at a frame header, with no metadata before it.

### Files in Ogg

The testbench has no files in Ogg. The test therefore puts each file whose metadata can be read into Ogg pages of about 5 KiB, so that most frames go on in the next page. Such a file has to decode to the same samples as the native one, with the same length and the same damage counts. The seeks in it are checked as well.

## Results

The conformance test records these results and fails when one changes. This rewrites them, with `FLAC_DECODER_CONFORMANCE` set:

```sh
go test -run '^TestConformance$' ./internal/conformance -update
```

Every valid file is exact. Two of the faulty files are not:

- `faulty` 08 has blocks of 65,536 samples, which the format forbids, since STREAMINFO cannot describe them. The decoder refuses these frames, as libFLAC does. Only the last block is smaller and decodes. The samples end before the length in STREAMINFO, so the stream counts as cut.
- `faulty` 11 has a metadata block with a wrong length that leads into the audio, past the first three frames. A stream cannot go back, so those frames become silence. `Open` goes back and decodes all of it.

<!-- results start -->
75 of 75 valid files and 9 of 11 faulty files decode bit for bit. 83 files also decode to the same samples in Ogg.

| Group | File | Sample rate | Channels | Bits | Samples | Result |
| --- | --- | --- | --- | --- | --- | --- |
| `subset` | 01 - blocksize 4096 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 02 - blocksize 4608 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 03 - blocksize 16 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 04 - blocksize 192 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 05 - blocksize 254 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 06 - blocksize 512 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 07 - blocksize 725 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 08 - blocksize 1000 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 09 - blocksize 1937 | 44100 Hz | 2 | 16 | 308700 | exact |
| `subset` | 10 - blocksize 2304 | 44100 Hz | 2 | 16 | 309133 | exact |
| `subset` | 11 - partition order 8 | 44100 Hz | 2 | 16 | 243074 | exact |
| `subset` | 12 - qlp precision 15 bit | 44100 Hz | 2 | 16 | 218644 | exact |
| `subset` | 13 - qlp precision 2 bit | 44100 Hz | 2 | 16 | 218498 | exact |
| `subset` | 14 - wasted bits | 44100 Hz | 2 | 16 | 218101 | exact |
| `subset` | 15 - only verbatim subframes | 44100 Hz | 2 | 16 | 220254 | exact |
| `subset` | 16 - partition order 8 containing escaped partitions | 44100 Hz | 2 | 16 | 205886 | exact |
| `subset` | 17 - all fixed orders | 44100 Hz | 2 | 16 | 234514 | exact |
| `subset` | 18 - precision search | 44100 Hz | 2 | 16 | 219868 | exact |
| `subset` | 19 - samplerate 35467Hz | 35467 Hz | 2 | 16 | 353378 | exact |
| `subset` | 20 - samplerate 39kHz | 39000 Hz | 2 | 16 | 193198 | exact |
| `subset` | 21 - samplerate 22050Hz | 22050 Hz | 2 | 16 | 109266 | exact |
| `subset` | 22 - 12 bit per sample | 44100 Hz | 2 | 12 | 218666 | exact |
| `subset` | 23 - 8 bit per sample | 44100 Hz | 2 | 8 | 339973 | exact |
| `subset` | 24 - variable blocksize file created with flake revision 264 | 44100 Hz | 2 | 16 | 1102556 | exact |
| `subset` | 25 - variable blocksize file created with flake revision 264, modified to create smaller blocks | 44100 Hz | 2 | 16 | 1102793 | exact |
| `subset` | 26 - variable blocksize file created with CUETools.Flake 2.1.6 | 44100 Hz | 2 | 16 | 1101528 | exact |
| `subset` | 27 - old format variable blocksize file created with Flake 0.11 | 44100 Hz | 2 | 16 | 1133090 | exact |
| `subset` | 28 - high resolution audio, default settings | 96000 Hz | 2 | 24 | 838036 | exact |
| `subset` | 29 - high resolution audio, blocksize 16384 | 96000 Hz | 2 | 24 | 768601 | exact |
| `subset` | 30 - high resolution audio, blocksize 13456 | 96000 Hz | 2 | 24 | 768601 | exact |
| `subset` | 31 - high resolution audio, using only 32nd order predictors | 96000 Hz | 2 | 24 | 767880 | exact |
| `subset` | 32 - high resolution audio, partition order 8 containing escaped partitions | 96000 Hz | 2 | 24 | 767396 | exact |
| `subset` | 33 - samplerate 192kHz | 192000 Hz | 2 | 24 | 1539131 | exact |
| `subset` | 34 - samplerate 192kHz, using only 32nd order predictors | 192000 Hz | 2 | 24 | 1533344 | exact |
| `subset` | 35 - samplerate 134560Hz | 134560 Hz | 2 | 24 | 1077322 | exact |
| `subset` | 36 - samplerate 384kHz | 384000 Hz | 2 | 24 | 3078272 | exact |
| `subset` | 37 - 20 bit per sample | 96000 Hz | 2 | 20 | 767637 | exact |
| `subset` | 38 - 3 channels (3.0) | 44100 Hz | 3 | 16 | 168210 | exact |
| `subset` | 39 - 4 channels (4.0) | 44100 Hz | 4 | 16 | 253762 | exact |
| `subset` | 40 - 5 channels (5.0) | 44100 Hz | 5 | 16 | 251076 | exact |
| `subset` | 41 - 6 channels (5.1) | 44100 Hz | 6 | 16 | 357223 | exact |
| `subset` | 42 - 7 channels (6.1) | 44100 Hz | 7 | 16 | 405749 | exact |
| `subset` | 43 - 8 channels (7.1) | 44100 Hz | 8 | 16 | 438530 | exact |
| `subset` | 44 - 8-channel surround, 192kHz, 24 bit, using only 32nd order predictors | 192000 Hz | 8 | 24 | 2896157 | exact |
| `subset` | 45 - no total number of samples set | 48000 Hz | 2 | 16 | 336410 | exact |
| `subset` | 46 - no min-max framesize set | 48000 Hz | 2 | 16 | 282866 | exact |
| `subset` | 47 - only STREAMINFO | 48000 Hz | 2 | 16 | 232608 | exact |
| `subset` | 48 - Extremely large SEEKTABLE | 48000 Hz | 2 | 16 | 259884 | exact |
| `subset` | 49 - Extremely large PADDING | 48000 Hz | 2 | 16 | 258939 | exact |
| `subset` | 50 - Extremely large PICTURE | 48000 Hz | 2 | 16 | 265617 | exact |
| `subset` | 51 - Extremely large VORBISCOMMENT | 48000 Hz | 2 | 16 | 289972 | exact |
| `subset` | 52 - Extremely large APPLICATION | 48000 Hz | 2 | 16 | 317876 | exact |
| `subset` | 53 - CUESHEET with very many indexes | 48000 Hz | 2 | 16 | 2910025 | exact |
| `subset` | 54 - 1000x repeating VORBISCOMMENT | 48000 Hz | 2 | 16 | 433151 | exact |
| `subset` | 55 - file 48-53 combined | 44100 Hz | 2 | 16 | 2646000 | exact |
| `subset` | 56 - JPG PICTURE | 44100 Hz | 2 | 16 | 220026 | exact |
| `subset` | 57 - PNG PICTURE | 44100 Hz | 2 | 16 | 221623 | exact |
| `subset` | 58 - GIF PICTURE | 44100 Hz | 2 | 16 | 219826 | exact |
| `subset` | 59 - AVIF PICTURE | 44100 Hz | 2 | 16 | 221423 | exact |
| `subset` | 60 - mono audio | 44100 Hz | 1 | 16 | 227247 | exact |
| `subset` | 61 - predictor overflow check, 16-bit | 44100 Hz | 1 | 16 | 227247 | exact |
| `subset` | 62 - predictor overflow check, 20-bit | 44100 Hz | 1 | 20 | 227247 | exact |
| `subset` | 63 - predictor overflow check, 24-bit | 44100 Hz | 1 | 24 | 227247 | exact |
| `subset` | 64 - rice partitions with escape code zero | 44100 Hz | 1 | 16 | 187998 | exact |
| `uncommon` | 01 - changing samplerate | 32000 Hz | 2 | 16 | 163840 | exact |
| `uncommon` | 01 - changing samplerate | 24000 Hz | 2 | 16 | 114688 | exact |
| `uncommon` | 01 - changing samplerate | 16000 Hz | 2 | 16 | 77824 | exact |
| `uncommon` | 01 - changing samplerate | 48000 Hz | 2 | 16 | 199395 | exact |
| `uncommon` | 02 - increasing number of channels | 44100 Hz | 1 | 16 | 147456 | exact |
| `uncommon` | 02 - increasing number of channels | 44100 Hz | 2 | 16 | 163840 | exact |
| `uncommon` | 02 - increasing number of channels | 44100 Hz | 6 | 16 | 327560 | exact |
| `uncommon` | 03 - decreasing number of channels | 44100 Hz | 4 | 16 | 180224 | exact |
| `uncommon` | 03 - decreasing number of channels | 44100 Hz | 2 | 16 | 73728 | exact |
| `uncommon` | 03 - decreasing number of channels | 44100 Hz | 1 | 16 | 121274 | exact |
| `uncommon` | 04 - changing bitdepth | 44100 Hz | 1 | 16 | 139264 | exact |
| `uncommon` | 04 - changing bitdepth | 44100 Hz | 1 | 8 | 155648 | exact |
| `uncommon` | 04 - changing bitdepth | 44100 Hz | 1 | 24 | 200320 | exact |
| `uncommon` | 05 - 32bps audio | 44100 Hz | 2 | 32 | 515577 | exact |
| `uncommon` | 06 - samplerate 768kHz | 768000 Hz | 2 | 24 | 8049619 | exact |
| `uncommon` | 07 - 15 bit per sample | 44100 Hz | 2 | 15 | 518462 | exact |
| `uncommon` | 08 - blocksize 65535 | 44100 Hz | 2 | 16 | 465905 | exact |
| `uncommon` | 09 - Rice partition order 15 | 24000 Hz | 1 | 16 | 105083 | exact |
| `uncommon` | 10 - file starting at frame header | 44100 Hz | 1 | 16 | 664669 | exact |
| `uncommon` | 11 - file starting with unparsable data | 44100 Hz | 1 | 16 | 568394 | exact |
| `faulty` | 01 - wrong max blocksize | 24000 Hz | 1 | 16 | 101999 | exact |
| `faulty` | 02 - wrong maximum framesize | 44100 Hz | 1 | 16 | 195891 | exact |
| `faulty` | 03 - wrong bit depth | 24000 Hz | 1 | 16 | 89903 | exact |
| `faulty` | 04 - wrong number of channels | 24000 Hz | 1 | 16 | 97391 | exact |
| `faulty` | 05 - wrong total number of samples | 24000 Hz | 1 | 16 | 109487 | exact |
| `faulty` | 06 - missing streaminfo metadata block | 24000 Hz | 1 | 16 | 69743 | exact |
| `faulty` | 07 - other metadata blocks preceding streaminfo metadata block | 24000 Hz | 1 | 16 | 106031 | exact |
| `faulty` | 08 - blocksize 65536 | 44100 Hz | 1 | 16 | 22956 | ends with an error, unexpected EOF |
| `faulty` | 09 - blocksize 1 | 24000 Hz | 1 | 16 | 41519 | exact |
| `faulty` | 10 - invalid vorbis comment metadata block | 24000 Hz | 1 | 16 | 119279 | exact |
| `faulty` | 11 - incorrect metadata block length | 24000 Hz | 1 | 16 | 64559 | differs, 64559 samples expected |
<!-- results end -->
