# Contributing to flac-decoder

Thank you for helping with the decoder. This guide explains how to work on it and test it. Coding agents also follow [AGENTS.md](AGENTS.md).

## Contents

- [Contents](#contents)
- [Setup](#setup)
- [The Gate](#the-gate)
- [Other Tasks](#other-tasks)
- [Packages](#packages)
- [Decoder Rules](#decoder-rules)
  - [Dependencies](#dependencies)
  - [Damage](#damage)
  - [Allocations](#allocations)
  - [Sources](#sources)
- [Code Style](#code-style)
- [Tests](#tests)
  - [Conformance](#conformance)
- [Documentation](#documentation)
- [Commit Messages](#commit-messages)
- [Pull Requests](#pull-requests)
- [Semantic Releases](#semantic-releases)
- [AI-Assisted Contributions](#ai-assisted-contributions)
- [License](#license)

## Setup

| Tool | Needed for |
| --- | --- |
| [Go](https://go.dev/dl/), the version in `go.mod` | Building and testing |
| [Task](https://taskfile.dev) | Running the tasks |
| [golangci-lint](https://golangci-lint.run) v2 | `task fmt` and `task lint` |
| [betteralign](https://github.com/dkorunic/betteralign) | Aligning struct fields in `task fmt` and `task lint` |
| [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) | `task vuln` |

```sh
git clone https://github.com/nicholas-fedor/flac-decoder.git
cd flac-decoder
task check
```

The first `task check` downloads about 296 MB of test files. The race detector needs cgo and a C toolchain. Where there is none, set `FLAC_DECODER_RACE` to an empty value.

## The Gate

Every change must pass `task check`. It runs these tasks in order:

1. `fmt` formats the code with golangci-lint and aligns struct fields with betteralign.
2. `vet` runs go vet for the host, then for linux/386, linux/arm64, darwin/arm64 and windows/amd64. On linux/386, it catches numbers that do not fit an `int` of 32 bits.
3. `modernize` fails when `go fix` suggests a change. `FIX=true task modernize` applies them.
4. `test` fills the conformance cache, then runs every test with the race detector and fails below 80% coverage.
5. `lint` checks that `go.mod` is tidy, then runs golangci-lint and betteralign. It must report 0 issues.
6. `vuln` reports known vulnerabilities with govulncheck.

CI runs the tests on Linux, macOS and Windows. It also runs the static checks above, govulncheck and gosec. It does not run the conformance test or enforce the coverage gate, so only `task check` runs the whole gate.

## Other Tasks

| Task | What it does |
| --- | --- |
| `task conformance` | Fills the conformance cache, fetching only the files it lacks |
| `task bench` | Runs the benchmarks with allocation counts |
| `task fuzz` | Runs each fuzz target for 30 seconds. `FUZZTIME=10m` sets another length |
| `task update` | Updates every dependency to its latest release and tidies `go.mod` |
| `task clean` | Removes the coverage profile |

## Packages

The public packages are `flac` at the root, [frame](frame) and [metadata](metadata). The [README](README.md#packages) lists them, and their package documentation describes them.

| Internal package | Role |
| --- | --- |
| [internal/timeline](internal/timeline) | Turns the numbers in frame headers into sample positions, and searches a file for a sample |
| [internal/block](internal/block) | Decodes and checks a whole frame, and gives out its samples interleaved |
| [internal/source](internal/source) | Reads the bytes of a native or an Ogg stream, and finds the frame headers in them |
| [internal/walk](internal/walk) | Goes through the frames of a stream, puts silence in the place of damaged ones, and moves to a sample |
| [internal/survey](internal/survey) | Tells the frames of the stream that a file starts with from all others, and finds its length |
| [internal/ogg](internal/ogg) | Takes the FLAC stream out of the pages of an Ogg file |
| [internal/bits](internal/bits) | Reads numbers and Rice codes from the bits of a frame |
| [internal/subframe](internal/subframe) | Decodes the subframe of a channel into its samples |
| [internal/conformance](internal/conformance) | Proves the decoder against the FLAC decoder testbench, with the command that fetches it in `internal/conformance/fetch` |
| [internal/flactest](internal/flactest) | Builds bitstreams for tests from its own field definitions, and gives readers that fail |

## Decoder Rules

These rules keep the decoder's goals. [Design](docs/design.md) gives the reasons for each.

### Dependencies

Production code imports only the standard library and the module's own packages. `frame` and `internal/ogg` import nothing of the module, and `metadata` imports only `internal/ogg`. `internal/timeline` imports only `frame` and `metadata`, and `internal/block` imports only `frame`, `internal/bits` and `internal/subframe`. `internal/source` imports only `frame`, `metadata`, `internal/ogg` and `internal/timeline`. `internal/walk` imports only `frame`, `metadata`, `internal/bits`, `internal/block`, `internal/source` and `internal/timeline`. `internal/survey` imports only `frame`, `internal/source`, `internal/timeline` and `internal/walk`. Tests may also import testify. depguard enforces these rules. The decoder is scalar Go with no assembly.

### Damage

Damage in a bitstream never ends a stream. The decoder turns a damaged frame into silence of the same length.

### Allocations

No allocation is sized by a header field alone. Bound it by the format's own limits or by the data that is there.

### Sources

Code comments cite no sources. [References](docs/references.md) lists every source, and [Provenance](docs/provenance.md) says what each part was written from. Code adapted from another decoder gets a row in Provenance with its licence. Any source may be studied for how it behaves. Code and data are adapted only from sources in the public domain or under a permissive licence, such as MIT, BSD, Apache-2.0 or CC0. Code under the GPL, LGPL or MPL is never adapted.

## Code Style

- Every Go file starts with the copyright line and `SPDX-License-Identifier: Apache-2.0`.
- Every package has a `doc.go`. Every declaration has a doc comment, with `Parameters:` and `Returns:` sections on functions and methods.
- A doc comment opens with a one-sentence summary. Details go in a paragraph of their own.
- Comments describe what the code does now and why, never its history.
- Names follow the bitstream's vocabulary. A type is named for the data it holds, never for an operation or a feature.
- Errors are package sentinels such as `ErrOutOfRange`, wrapped with `%w` and checked with `errors.Is`.
- Struct literals set every field, and every `switch` has a `default`.
- Lines stay within 120 columns, and files within 400 lines.
- Imports form three groups: the standard library, third-party modules, then `github.com/nicholas-fedor/flac-decoder`.
- Every `//nolint` names the linter and gives a reason.

## Tests

Each production file has a white-box test file. A package that decodes or parses also has the other files below.

| File | Holds |
| --- | --- |
| `<file>_test.go` | White-box tests of one production file |
| `<pkg>_integration_test.go` | Black-box tests that use only the package's exported API |
| `<pkg>_fuzz_test.go` | Fuzz targets |
| `<pkg>_benchmark_test.go` | Benchmarks of the stages on the decoding path |
| `<pkg>_example_test.go` | Examples of a public package's API |

- **Style:** tests are table-driven with `t.Run` and call `t.Parallel()` wherever it is safe. Every test, table and helper has a doc comment. testify's `require` makes fatal checks and `assert` the rest.
- **Fuzzing:** a crasher stays as a regression seed under the package's `testdata/fuzz/<FuzzName>/`.
- **Fixtures:** files under `testdata/` come from the `generate.sh` beside them. Tests that need a damaged or unusual stream build it with `internal/flactest`.
- **Network:** `go test` never reaches the network. Only the fetch command does.
- **Bugs:** a test that exposes a bug stays in the suite. Fix the bug rather than weaken the test.

### Conformance

The internal package [conformance](internal/conformance) proves the decoder against the FLAC decoder testbench. Its files are too large to commit. `task conformance` fetches them into a cache, by default `$XDG_CACHE_HOME/flac-decoder/conformance`, and checks their SHA-256.

- `FLAC_DECODER_CONFORMANCE` names the cache. The tasks set it, and the conformance test reads it. Give `go test` an absolute path, since it runs each test in the directory of its package.
- Without it, `go test` skips the conformance test. With it, a missing file fails the test.
- `go test -run '^TestConformance$' ./internal/conformance -update` rewrites the results in [Conformance](docs/conformance.md).

## Documentation

- [README.md](README.md) is for users of the module.
- [Design](docs/design.md) records the decisions behind each part. A change of behavior updates its section and the contents list in the same commit.
- A change of the decoder's speed updates the figures in [Performance](docs/design.md#performance) and in the README from a run of `task bench`.
- [Conformance](docs/conformance.md) has its results written by its test. Never edit them by hand.
- [References](docs/references.md) and [Provenance](docs/provenance.md) gain a row for each new source.
- Markdown is never hard-wrapped, and headings capitalize every major word.

## Commit Messages

The project uses [Conventional Commits](https://www.conventionalcommits.org) with the Angular types:

```text
<type>(<scope>): <subject>

- <bullet point 1>
- <bullet point 2>
- <bullet point 3>
```

- **Types:** `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore` and `revert`.
- **Scope** names the package the change lives in, such as `frame`. A change to the root package, or one across packages, has no scope.
- **Subject:** imperative, lower case, no trailing period.
- **Body:** up to 5 bullet points, most significant first, each imperative and starting with a capital letter. No prose body.
- Add a footer only for a breaking change or an issue reference.

## Pull Requests

- Open pull requests against `main`. Keep each one to a single change.
- The title uses the commit format.
- The body follows this layout:

  ```markdown
  This PR <brief 2-3 sentence description>

  ## Problem

  <prose>

  ## Solution

  <prose>

  ## Changes

  - <flat bullet>
  - <flat bullet>
  ```

- State in the body that `task check` passes. Every CI check must pass too.

## Semantic Releases

Versions follow [Semantic Versioning](https://semver.org). Fixes go in patch releases and new API in minor releases. Only a breaking change takes a major release, and that holds in v0 too.

From v2 on, the module path ends in the major version, as [Go's guide to major versions](https://go.dev/doc/modules/major-version) describes. Before tagging v2, change the path in `go.mod` and in every import within the module.

Maintainers release from an up-to-date `main` with `task tag:bump-patch`, `task tag:bump-minor` or `task tag:bump-major`. Each finds the latest `vX.Y.Z` tag on origin and asks before it tags the next version. Then it pushes the tag. It refuses to tag in these cases:

- The branch is not `main`.
- The tree has changes.
- `main` differs from origin's.
- The commit already has a release tag.

The Release workflow checks the tag and runs the tests. Then it asks the Go module proxy and pkg.go.dev for the new version. It also publishes a GitHub release with that version's changelog entries as its notes.

A published release locks its tag, so a mistake needs a new version. To publish a release for a tag that passed its tests but has none, start the Release workflow by hand with that tag. A manual start only publishes the release.

On every push to `main`, the Update Changelog workflow opens a pull request with the changelog that git-cliff writes from the commits.

## AI-Assisted Contributions

AI tools are welcome, on the same terms as any other code:

- You review and understand every line you submit.
- You can explain what it does and why.
- It passes the gate and the review like any other change.

## License

By contributing, you agree that your contributions are licensed under the [Apache License 2.0](LICENSE).
