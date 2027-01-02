<!-- markdownlint-disable MD024 -->
# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Chores

- Update peter-evans/create-pull-request action to v8.1.7 by @renovate[bot] in [#54](https://github.com/nicholas-fedor/flac-decoder/pull/54)
- Update peter-evans/create-pull-request action to v8.1.6 by @renovate[bot] in [#52](https://github.com/nicholas-fedor/flac-decoder/pull/52)
- Update copyright year to 2027 by @nicholas-fedor in [#50](https://github.com/nicholas-fedor/flac-decoder/pull/50)

## [0.2.0] - 2026-12-30

### Added

- Go on after a change of audio format by @nicholas-fedor in [#26](https://github.com/nicholas-fedor/flac-decoder/pull/26)
- Expose the STREAMINFO of an open stream by @nicholas-fedor in [#22](https://github.com/nicholas-fedor/flac-decoder/pull/22)

### Changed

- Skip metadata blocks that are not needed by @nicholas-fedor in [#44](https://github.com/nicholas-fedor/flac-decoder/pull/44)
- Start with a smaller buffer for metadata by @nicholas-fedor in [#24](https://github.com/nicholas-fedor/flac-decoder/pull/24)

### Chores

- Update zizmorcore/zizmor-action action to v0.10.0 by @renovate[bot] in [#36](https://github.com/nicholas-fedor/flac-decoder/pull/36)
- Update peter-evans/create-pull-request action to v8.1.5 by @renovate[bot] in [#30](https://github.com/nicholas-fedor/flac-decoder/pull/30)
- Update nicholas-fedor/actionlint-action action to v1.0.21 by @renovate[bot] in [#11](https://github.com/nicholas-fedor/flac-decoder/pull/11)

### Fixed

- Give bytes outside the pages without waiting by @nicholas-fedor in [#42](https://github.com/nicholas-fedor/flac-decoder/pull/42)
- Use the STREAMINFO of the stream that plays by @nicholas-fedor in [#40](https://github.com/nicholas-fedor/flac-decoder/pull/40)
- Play the FLAC stream after one that breaks off in Ogg by @nicholas-fedor in [#38](https://github.com/nicholas-fedor/flac-decoder/pull/38)
- Report an Ogg stream that lacks its last page as cut by @nicholas-fedor in [#34](https://github.com/nicholas-fedor/flac-decoder/pull/34)
- Skip frames inside the metadata of a later stream by @nicholas-fedor in [#32](https://github.com/nicholas-fedor/flac-decoder/pull/32)
- Seek past foreign frames of another format by @nicholas-fedor in [#28](https://github.com/nicholas-fedor/flac-decoder/pull/28)
- End with io.EOF when silence completes the length by @nicholas-fedor in [#20](https://github.com/nicholas-fedor/flac-decoder/pull/20)
- Count each damaged frame once in every gap by @nicholas-fedor in [#18](https://github.com/nicholas-fedor/flac-decoder/pull/18)
- Open a damaged stream the same way for every read size by @nicholas-fedor in [#16](https://github.com/nicholas-fedor/flac-decoder/pull/16)
- Start a stream that is joined midway at its first whole frame by @nicholas-fedor in [#10](https://github.com/nicholas-fedor/flac-decoder/pull/10)
- Give silence for all damaged frames of a long gap by @nicholas-fedor in [#8](https://github.com/nicholas-fedor/flac-decoder/pull/8)

### Tests

- Run table cases as parallel subtests by @nicholas-fedor in [#48](https://github.com/nicholas-fedor/flac-decoder/pull/48)
- Run table cases as parallel subtests by @nicholas-fedor in [#46](https://github.com/nicholas-fedor/flac-decoder/pull/46)
- Compare seeks strictly only where each sample has one place by @nicholas-fedor in [#14](https://github.com/nicholas-fedor/flac-decoder/pull/14)

## [0.1.0] - 2026-12-27

### Added

- Decode FLAC in Ogg by @nicholas-fedor
- Take the FLAC stream out of an Ogg file by @nicholas-fedor
- Add seeking, positions and silence for damage by @nicholas-fedor
- Decode streams to interleaved samples by @nicholas-fedor
- Add frame and metadata packages by @nicholas-fedor

### Changed

- Leave bots out of the new contributors by @nicholas-fedor
- Group the release notes by commit type by @nicholas-fedor
- Check pull requests in place of pushes to main by @nicholas-fedor
- Add the measured speed by @nicholas-fedor
- Run the missing static checks by @nicholas-fedor
- Publish a GitHub release for each tag by @nicholas-fedor
- Move the survey of a file's frames to internal/survey by @nicholas-fedor
- Move the walk through the frames to internal/walk by @nicholas-fedor
- Move the reading of a stream to internal/source by @nicholas-fedor
- Move the samples of a frame to internal/block by @nicholas-fedor
- Move the positions of samples to internal/timeline by @nicholas-fedor
- Hold the searched part of a file as one value by @nicholas-fedor
- Vet the code for a 32-bit target by @nicholas-fedor
- Read headers ahead when Open looks for the length by @nicholas-fedor
- Skip bytes that cannot start a header by @nicholas-fedor
- Move the search for frame headers to its own file by @nicholas-fedor
- Give up a buffer that damage has grown by @nicholas-fedor
- Find the sample of a seek with fewer reads by @nicholas-fedor
- Check the range of four samples at a time by @nicholas-fedor
- Speed up both kinds of prediction by @nicholas-fedor
- Read several Rice codes from one word by @nicholas-fedor
- Fold the data of a CRC-16 by @nicholas-fedor

### Chores

- Update codecov/codecov-action action to v7.2.0 by @renovate[bot]
- Update nicholas-fedor/govulncheck-action action to v1.1.4 by @renovate[bot]
- Add project scaffold by @nicholas-fedor

### Fixed

- Find the end of a stream beside a long video by @nicholas-fedor
- Limit the work of the first look in Open by @nicholas-fedor
- Count all the work of a search in Open by @nicholas-fedor
- Read the pages before they prove a length wrong by @nicholas-fedor
- Leave a video out of the byte counts by @nicholas-fedor
- Go on where the first page of a stream comes again by @nicholas-fedor
- Let the audio decide whether a stream starts again by @nicholas-fedor
- Separate other streams from frames past the declared length by @nicholas-fedor
- Go past foreign markers when STREAMINFO has the length by @nicholas-fedor
- End a damaged stream at the length in STREAMINFO by @nicholas-fedor
- Seek past foreign frames and missing parts by @nicholas-fedor
- Keep the length of a file that ends with a repeat by @nicholas-fedor
- End the length at another stream whose first frame is damaged by @nicholas-fedor
- Play an ogg file the same again after a seek by @nicholas-fedor
- Keep the audio that a wrong metadata size leads over by @nicholas-fedor
- Stop reading when the context ends by @nicholas-fedor
- Leave damage that a seek passes over out of the counts by @nicholas-fedor
- Keep the length and seeks in the first stream of a file by @nicholas-fedor
- Accept sample numbers above 31 bits in old streams by @nicholas-fedor

### Tests

- Share the stream builders through flactest by @nicholas-fedor
- Count valid and faulty files apart by @nicholas-fedor
- Decode every file in Ogg as well by @nicholas-fedor
- Cover numbers that show late what they count by @nicholas-fedor

### New Contributors

- @nicholas-fedor made their first contribution

## Compare Releases

- [unreleased](https://github.com/nicholas-fedor/flac-decoder/compare/v0.2.0...HEAD)
- [0.2.0](https://github.com/nicholas-fedor/flac-decoder/compare/v0.1.0...v0.2.0)

<!-- generated by git-cliff -->
