# mozjpeg-cli implementation plan

**Status:** Draft for review. No code, dependency installation, wasm build or release starts until the review gate below is cleared.

**Working name:** repository `mozjpeg-cli`, binary `mozjpeg`.

## Review gate

Charles will review this plan with a more powerful frontier model before any build starts. The review is a hard gate, not a formality.

Do not do any of the following before the review is complete:

- Scaffold the Go project.
- Install Go modules.
- Build the wasm module.
- Write production code.
- Cut a release.

Wait until all three boxes are ticked:

- [ ] Charles has reviewed this plan with a more powerful frontier model.
- [ ] The review findings are recorded in the table below.
- [ ] Charles has approved the plan or approved a revised version.

| Date | Reviewer | Decision | Notes |
|---|---|---|---|
| | | | |

## Name

The working name is `mozjpeg-cli` for the repository and `mozjpeg` for the binary.

The name says what the tool does and avoids presenting it as the upstream MozJPEG project. The README will state that the tool is unofficial and not affiliated with Mozilla.

Alternatives considered:

- `wasmjpeg`: distinctive and available, but emphasises the implementation rather than the MozJPEG interface.
- `cjpeg-wasm`: ties the project to one upstream command name.
- `mozjpeg-wasm`: already used by browser-focused wrappers.
- `mozjpeg-go`: rejected. The name is held by an empty placeholder repository, and "go" describes the implementation rather than the user benefit. It also suggests a Go library or binding, which this is not. The mature Go library in this space is `nickalie/go-mozjpegbin`, which shells out to native `cjpeg` and `jpegtran` and still needs those binaries installed.

A GitHub name search on 13 December 2026 found no exact `mozjpeg-cli` repository. The recommendation is to keep the generic name because it is clear, searchable and accurate. The README carries the "unofficial" disclaimer that the name alone cannot.

The module path is provisionally `github.com/charlesroper/mozjpeg-cli`. Confirm the final repository owner and name before the first code commit. A rename before the build changes only the repository path and module path.

## What this is

A small Go command-line tool that encodes images to JPEG with MozJPEG. MozJPEG is compiled to WebAssembly and runs inside the Go process through wazero. Users download one executable for their platform. They do not install a runtime, a shared library or a separate encoder.

The problem: native MozJPEG needs cgo and a separate build for every operating system and CPU architecture. That makes reliable downloads difficult. A pure Go wrapper around the same wasm module gives identical encoder behaviour on every platform and cross-compiles with `CGO_ENABLED=0`.

This is not a new JPEG encoder. It is a portable interface to MozJPEG.

## Goals

- Ship one executable per platform with the wasm module embedded.
- Produce the same MozJPEG output on Linux, macOS and Windows.
- Offer a small, predictable CLI for common web image encoding.
- Avoid silent data loss: metadata, orientation, alpha and colour profiles.
- Keep builds reproducible and releases checksummed.
- Keep the code small enough to audit in one sitting.

## Non-goals

- Batch folder processing.
- Resizing, cropping or perceptual quality search.
- WebP, AVIF, BMP or HEIC input.
- Full cjpeg flag compatibility.
- A graphical interface.
- Downloading wasm at runtime.
- Lossless JPEG transforms in version 1. A `jpegtran` mode can follow.

## User interface

```bash
mozjpeg -q 85 -o banner.jpg banner.png
mozjpeg -q 90 --sample 4:4:4 -o text.jpg text.png
mozjpeg -o - input.png > output.jpg
```

### Flags

| Flag | Default | Purpose |
|---|---|---|
| `-q`, `--quality` | `85` | JPEG quality from 1 to 100. |
| `-o`, `--output` | Derived from input | Output path, or `-` for stdout. |
| `--progressive` | On | Write a progressive JPEG. |
| `--baseline` | Off | Write a baseline JPEG instead. |
| `--sample` | `4:2:0` | Chroma subsampling: `4:2:0`, `4:2:2` or `4:4:4`. |
| `--grayscale` | Off | Encode a grayscale JPEG. |
| `--background` | `#ffffff` | Colour used to flatten alpha. |
| `--strip` | Off | Drop metadata instead of preserving it. |
| `--force` | Off | Allow overwriting an existing output file. |
| `--wasm` | Embedded | Use an external `cjpeg.wasm` for testing. |
| `--` | None | Pass remaining arguments directly to cjpeg. |
| `-version` | None | Print tool, MozJPEG, wazero and wasm versions. |
| `-h`, `--help` | None | Print usage. |

### Behaviour

- If `--output` is omitted, replace the input extension with `.jpg`. If the input is already `.jpg` or `.jpeg`, use `<base>.mozjpeg.jpg` to avoid overwriting the source.
- Refuse to overwrite an existing output file unless `--force` is set.
- Read from stdin when the input is `-`. Stage stdin through a temporary file so cjpeg still receives a seekable file.
- Write to stdout when the output is `-`. Diagnostics always go to stderr.
- Exit with `0` on success, `1` for a usage error and `2` for a read, decode or encode error.
- Print no progress output by default. A future `--verbose` flag can add encoder diagnostics.
- Reject an output path that resolves to the input path unless `--force` is set.

## Architecture

```text
cmd/mozjpeg/main.go        flag parsing and process exit
internal/cli/              usage, validation, output naming
internal/encode/           decode, PPM staging, wasm invocation
internal/jpegmeta/         APP segment copy, orientation, ICC handling
internal/wasm/             embedded cjpeg.wasm and wazero runner
testdata/                  small image fixtures
```

### Data flow

1. Parse flags and validate the input and output paths.
2. Detect the input format and decode it to 8-bit pixels.
3. Flatten alpha onto the background colour.
4. Write a binary PPM or PGM file to a temporary directory.
5. Run the embedded `cjpeg.wasm` through wazero with the temporary directory mounted.
6. Verify that the output starts with a JPEG SOI marker and ends with EOI.
7. Copy permitted metadata segments from the source to the output.
8. Write the result to the destination through a temporary file and rename.
9. Remove the temporary directory.

### Why temporary files

Wazero file mounts are already proven in picrunch. cjpeg also expects file paths and may seek while reading. Staging through a temporary directory avoids uncertainty around stdin behaviour and keeps error handling simple. Stdin and stdout are still supported at the CLI boundary by staging them through the same temporary directory.

The temporary directory is the only host path mounted into the wasm sandbox. Mount it read-write. Pass guest paths such as `/work/input.ppm` and `/work/output.jpg`. Do not expose the user's filesystem beyond that directory.

### WebAssembly runner

- Use `github.com/tetratelabs/wazero` version 1.10.1, the version already exercised by picrunch.
- Instantiate WASI Preview 1 with `wasi_snapshot_preview1`.
- Compile the embedded module once per process and instantiate a fresh module per encode.
- Set `WithArgs`, `WithStdin`, `WithStdout` and `WithStderr` explicitly.
- Capture stderr and include it in the error message, with the wasm exit code.
- Do not enable network access. WASI Preview 1 has no sockets, and the runner must not add any.

## Input handling

| Input | Version 1 behaviour |
|---|---|
| PNG, 8-bit RGB/RGBA/gray/palette | Decode with `image/png`, flatten alpha, write PPM or PGM. |
| PNG, 16-bit | Downconvert to 8-bit with rounding and warn on stderr. |
| JPEG, RGB or grayscale | Decode with `image/jpeg`, write PPM or PGM. |
| JPEG, CMYK | Reject with a clear error. Convert to RGB only if a later version adds colour management. |
| PPM/PGM | Pass through to cjpeg after validation. |
| BMP, WebP, AVIF, TIFF, HEIC | Reject with a message that names the supported formats. |

### Alpha

JPEG has no alpha channel. Flatten transparent pixels onto `--background` before encoding. The default is white. Invalid colour values are a usage error.

### Colour

Preserve the source ICC profile where the container exposes one. For JPEG input, copy the APP2 ICC segments. For PNG input, extract the `iCCP` chunk and write it as an ICC APP2 segment. If the profile is missing, assume sRGB and document that assumption.

Do not convert pixel values between colour spaces in version 1. Copying the source profile describes the pixels correctly as long as the decoder returns the encoded values. If a future version adds colour conversion, it needs a dedicated library and tests.

### Orientation

Preserve EXIF orientation by default. When `--strip` is set and the source orientation is not `1`, apply the orientation to the pixels before encoding so the image does not rotate unexpectedly. A missing or malformed orientation tag is treated as `1`.

### Metadata

Preserve APP1 (EXIF and XMP), APP2 (ICC), APP13 (IPTC) and APP14 (Adobe) segments from JPEG input. Do not copy the source APP0 JFIF segment because cjpeg writes its own.

For PNG input, preserve `iCCP` and `eXIf` chunks where present. Warn about any other metadata that cannot be carried into JPEG.

`--strip` is the only way to drop metadata. Metadata is never dropped silently.

## Defaults

The default encode is quality `85`, progressive, optimised Huffman tables and 4:2:0 chroma subsampling.

These defaults suit photographic web images. Users who encode text or line art should pass `--sample 4:4:4`. Users who need smaller files can lower `--quality`. The defaults are a product decision and should be recorded in the README.

## WebAssembly build and provenance

Build `cjpeg.wasm` from pinned upstream sources:

- MozJPEG `v4.1.1`.
- wasi-sdk `wasi-sdk-35`.
- CMake target `cjpeg-static`.
- `-DBUILD=wasm`, fixed build stamps and `SOURCE_DATE_EPOCH`.
- `llvm-strip` the result.

Picrunch is a separate local image optimiser that already runs these modules with wazero. Its workflow at `.github/workflows/wasi.yml` builds them and is the reference recipe. Reuse it with attribution.

Commit the stripped `cjpeg.wasm` under `internal/wasm/` so a fresh clone can build without network access. Record its SHA-256 and the source commit in `internal/wasm/README.md`. CI rebuilds the module and compares the hash. If the build is not byte-reproducible, CI must at least run the checked-in module through the test suite and publish the build recipe.

The picrunch reference `cjpeg.wasm` build has PNG support disabled. That is acceptable because the Go wrapper decodes PNG and feeds PPM. Do not rebuild MozJPEG with libpng unless a measured reason appears.

`jpegtran.wasm` is out of scope for version 1. The same workflow can build it for the later lossless mode.

## Cross-platform builds

| OS | Architectures | Notes |
|---|---|---|
| Linux | amd64, arm64 | Static binary, works on glibc and musl. |
| macOS | amd64, arm64 | Separate binaries. Universal binary optional later. |
| Windows | amd64, arm64 | arm64 only if CI and smoke tests pass. |

Build settings:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" ./cmd/mozjpeg
```

Wazero is pure Go, so no C toolchain is needed. The same wasm module is embedded in every binary.

## Testing

### Unit tests

- Flag parsing and validation.
- Output naming and overwrite refusal.
- Alpha flattening.
- PPM and PGM writers.
- JPEG APP segment parsing and copying.
- EXIF orientation parsing.
- CLI help and version output.

### Integration tests

Run the embedded wasm on small fixtures:

- 16x16 RGB PNG.
- 16x16 RGBA PNG.
- 16x16 grayscale PNG.
- 16-bit PNG.
- 32x32 JPEG with EXIF orientation.
- JPEG with an ICC profile.
- CMYK JPEG, expected to fail.
- PPM input.

Assertions:

- Output is a valid JPEG with the correct dimensions.
- Quality changes affect file size in the expected direction.
- Progressive and baseline outputs differ in marker structure.
- Metadata survives by default and disappears with `--strip`.
- Alpha is flattened to the requested background.
- The input file is never overwritten without `--force`.

### Golden test

Encode one fixed 32x32 fixture at quality 85 and compare the SHA-256 of the output. If MozJPEG or wazero updates change the hash, the test fails and the update is reviewed. Provide a documented `-update` path for the golden file.

### Fuzzing

Fuzz the JPEG marker parser and the argument parser. These are the two places where malformed input can cause panics or unexpected file access.

### CI matrix

Run `go test ./...`, `go vet ./...` and `gofmt -l` on Linux, macOS and Windows. Build each release binary and run a smoke test that encodes a fixture. Run the wasm build and checksum verification in a separate job.

## Release

Trigger releases from a `v*` tag.

Each release contains:

- Raw binaries for each platform.
- Compressed archives with the binary, `README.md`, `LICENSE` and `THIRD_PARTY_NOTICES`.
- `checksums.txt` with SHA-256 values.
- Release notes that state the MozJPEG version, wasm hash and wazero version.

Version output:

```text
mozjpeg 0.1.0
MozJPEG 4.1.1 (wasm)
wazero 1.10.1
wasm sha256 <hash>
go1.27.5 linux/arm64
```

The release pipeline must not download the wasm at runtime. The embedded module is the release artefact.

Optional distribution after version 1:

- `go install github.com/charlesroper/mozjpeg-cli/cmd/mozjpeg@latest`.
- Homebrew formula.
- Scoop or winget manifest.

## Licensing

The project needs its own licence before the first release. MIT or BSD-3-Clause are both suitable. MozJPEG, wazero and any other dependency keep their own licences.

Ship:

- `LICENSE` for this project.
- `THIRD_PARTY_NOTICES` with MozJPEG, wazero and pflag notices.
- The MozJPEG and wasi-sdk source URLs and versions used for the wasm build.

## Security

- The wasm module is trusted and embedded. There is no runtime download.
- The WASI sandbox exposes only the temporary work directory.
- No network access is available to the module.
- Release checksums let users verify downloads.
- Fuzz the marker parser before version 1.
- Treat image dimensions and memory use as untrusted input. Add a configurable pixel limit if large-image denial of service becomes a concern.

## Risks and trade-offs

| Risk | Impact | Mitigation |
|---|---|---|
| WebAssembly is slower than native MozJPEG | Longer encodes, especially for large images | Measure on 12 MP and 24 MP images. Document the result. Keep native builds as a future option. |
| Binary size grows with wazero | Larger download | Measure a stripped build. Accept a few MB if it buys portability. |
| Metadata handling is complex | Data loss or wrong colours | Preserve by default, test fixtures, `--strip` is explicit. |
| macOS Gatekeeper and Windows SmartScreen warn | Users may distrust the binary | Sign and notarise later, or document the warnings. |
| WebAssembly build is not reproducible | Supply-chain risk | Pin sources, publish hashes, verify in CI. |
| Windows path handling in WASI | Encode failures | Use guest paths and test on a Windows runner. |
| Mixed colour profiles | Wrong colours | Preserve ICC and do not convert pixels. |

## Open decisions for review

1. Is wazero with an embedded `cjpeg.wasm` the right trade-off against native cgo builds?
2. Is temporary-file staging the right choice for version 1, or should stdin and stdout be first-class?
3. Should the CLI use `pflag` or the standard library `flag` package?
4. Is quality 85 with progressive and 4:2:0 the right default?
5. Should metadata preservation include PNG `iCCP` and `eXIf` in version 1, or move to version 1.1?
6. The plan recommends committing the wasm module. Is that acceptable, or should CI build it only for releases?
7. Is Windows arm64 in scope for version 1?
8. Which project licence should be used?
9. Confirm the name `mozjpeg-cli` and binary `mozjpeg`; the alternatives and the availability check are recorded above.
10. Should version 1 include a `jpegtran` lossless mode, or defer it?

## Milestones

0. **Review gate.** Frontier model review and Charles's approval. No build.
1. **Scaffold.** Go module, CLI parsing, output naming, tests. No wasm yet.
2. **WebAssembly runner.** Embedded module, wazero mounts, PPM encode path.
3. **Input formats.** PNG, JPEG and PPM decode, alpha flattening.
4. **Metadata.** APP segment copy, ICC, orientation, `--strip`.
5. **Release.** CI matrix, checksums, notices, version 0.1.0.
6. **Lossless transforms.** `jpegtran` mode, version 0.2.0.

## Definition of done for version 0.1.0

- `mozjpeg` builds on Linux, macOS and Windows for the supported architectures.
- A PNG and a JPEG encode successfully through the embedded wasm.
- Metadata, ICC and orientation behave as described.
- `--strip`, `--force`, stdin and stdout work as described.
- Unit, integration, golden and fuzz tests pass.
- CI verifies the checked-in wasm checksum and rebuilds it where the build is reproducible.
- Release artefacts and checksums are published.
- README documents installation, usage, defaults and limitations.
- The licence and third-party notices are present.

## Review checklist for the frontier model

Please assess:

- Correctness of the wazero and WASI approach on the target platforms.
- Hidden portability problems, especially paths, stdin and file permissions.
- Whether the CLI contract is small enough and still complete.
- Whether the metadata, ICC and orientation rules avoid data loss.
- Whether the wasm build and release process is reproducible and auditable.
- Whether the scope is right for a first release.
- Any security or licensing gaps.
