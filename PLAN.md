# mozjpeg-cli implementation plan

**Status:** Approved for build. Review gate cleared on 13 December 2026.

**Name:** repository `mozjpeg-cli` (`github.com/charlesroper/mozjpeg-cli`), binary `mozjpeg`.

## Name

The working name is `mozjpeg-cli` for the repository and `mozjpeg` for the binary.

The name says what the tool does and avoids presenting it as the upstream MozJPEG project. The README will state that the tool is unofficial and not affiliated with Mozilla.

Alternatives considered:

- `wasmjpeg`: distinctive and available, but emphasises the implementation rather than the MozJPEG interface.
- `cjpeg-wasm`: ties the project to one upstream command name.
- `mozjpeg-wasm`: already used by browser-focused wrappers.
- `mozjpeg-go`: rejected. The name is held by an empty placeholder repository, and "go" describes the implementation rather than the user benefit. It also suggests a Go library or binding, which this is not. The mature Go library in this space is `nickalie/go-mozjpegbin`, which shells out to native `cjpeg` and `jpegtran` and still needs those binaries installed.

A GitHub name search on 13 December 2026 found no exact `mozjpeg-cli` repository. The recommendation is to keep the generic name because it is clear, searchable and accurate. The README carries the "unofficial" disclaimer that the name alone cannot.

The module path is `github.com/charlesroper/mozjpeg-cli` and the binary name is `mozjpeg` (confirmed during plan review).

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
| `--version` | None | Print tool, MozJPEG, wazero and wasm versions. |
| `-h`, `--help` | None | Print usage. |

Flags are parsed with `github.com/spf13/pflag`, so flags may appear before or after the input path.

### Behaviour

- If `--output` is omitted, replace the input extension with `.jpg`. If the input is already `.jpg` or `.jpeg`, use `<base>.mozjpeg.jpg` to avoid overwriting the source.
- Reject `--progressive` and `--baseline` passed together as a usage error.
- Refuse to overwrite an existing output file unless `--force` is set.
- Read from stdin when the input is `-`. If `--output` is omitted with `-` input, write to stdout (`-`). Refuse to write raw binary JPEG to a terminal (TTY) with a usage error.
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
internal/wasm/             embedded wasm modules and wazero runner
testdata/                  small image fixtures
```

**Layout in effect:** tickets #4 and #5 keep the CLI in the root `main.go` (package main) instead of the split above. #6's decode pipeline, #7's metadata module (`metadata.go`) and #10's `tran` code (`main.go` and `metadata.go`) follow the same root layout and `Run` seam. This deviation is owned by #5 for the root layout and by #10 for `tran`. Extracting `cmd/mozjpeg` plus `internal/cli` is deferred to a future ticket (the original trigger — decode and metadata modules landing — has passed, but extraction remains out of scope for those tickets).

### Data flow

1. Parse flags and validate the input and output paths.
2. Detect the input format and check dimensions via `image.DecodeConfig` against a fixed 100 MP cap before decoding.
3. Decode the input to 8-bit pixels (or validate PPM/PGM pass-through).
4. Flatten alpha onto the background colour, and apply EXIF orientation if `--strip` is set.
5. Encode pixels as binary PPM or PGM in memory and pipe them to the embedded `cjpeg.wasm` through WASI stdin, reading the JPEG from WASI stdout (ADR 0003).
6. Verify that the output starts with a JPEG SOI marker and ends with EOI.
7. Copy permitted metadata segments from the source to the output (unless `--strip` is set).
8. Write the result to stdout or to the destination via a temporary file created in the destination directory, `chmod` to `0644`, and rename (handling Windows overwrite-on-rename when `--force` is set).

### Tran data flow

`tran` transforms JPEG bytes losslessly through `jpegtran.wasm` without decoding them in Go (implemented by `runTran` in root `main.go`):

1. Validate `tran` flags and refuse binary stdout on a TTY (exit 1).
2. Read input bytes and reject non-JPEG content by its SOI marker (exit 2).
3. For `--crop`, enforce the 100 MP pixel cap (exit 2) and strict block-aligned geometry (exit 1).
4. Refuse an existing output or the input path without `--force` (exit 2).
5. Run `jpegtran.wasm` over WASI stdin with `-copy all` or `-copy none` and the operation switches (see `tranArgs` in root `main.go`).
6. For `--crop` with rotate or flip, run a crop-only pass before the transform pass.
7. After rotate or flip without `--strip`, set any non-1 EXIF orientation tag to 1 (`resetJpegExifOrientation` in `metadata.go`).
8. Write to stdout or with `writeFileAtomic`, reusing encode's output-safety helpers.

Net geometric switches apply rotate first, then flip (`netTransformArgs` in root `main.go`). Preserved segments and JFIF framing are emitted by the guest, never spliced in by the host.

### In-memory WASI I/O (ADR 0003)

Because the Go wrapper already decodes the input in memory, pixels are piped to `cjpeg.wasm` through WASI stdin and the encoded JPEG is read from WASI stdout. No host directories are mounted into the WASI sandbox, eliminating guest path mapping, Windows path issues, and temporary-directory cleanup. Milestone 2's first test verifies that `cjpeg`'s PPM reader works non-seekably over stdin.

### WebAssembly runner

- Use `github.com/samyfodil/wazy` version 0.10.0 on the `wazero`-compatible API subset (ADR 0005, superseding ADR 0001's runtime choice).
- Persist compiled machine code under `<os.UserCacheDir()>/mozjpeg/wasm-cache`, falling back silently to in-memory compilation if the cache directory cannot be used.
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

Preserve APP1 (EXIF and XMP), APP2 (ICC) and APP13 (IPTC) segments from JPEG input. Do not copy APP0 (JFIF) or APP14 (Adobe): cjpeg writes its own framing, and copying a source APP14 colour-transform marker onto cjpeg's YCbCr output can corrupt colours.

For PNG input, preserve `iCCP` and `eXIf` chunks where present. Warn about any other metadata that cannot be carried into JPEG.

`--strip` is the only way to drop metadata. Metadata is never dropped silently.

## Defaults

The default encode is quality `85`, progressive, optimised Huffman tables and 4:2:0 chroma subsampling.

These defaults suit photographic web images. Users who encode text or line art should pass `--sample 4:4:4`. Users who need smaller files can lower `--quality`. The defaults are a product decision and should be recorded in the README.

## WebAssembly build and provenance

Build `cjpeg.wasm` from pinned upstream sources:

- MozJPEG `v4.1.1`.
- wasi-sdk `wasi-sdk-35`.
- CMake `3.31.9`.
- CMake target `cjpeg-static`.
- `-DBUILD=wasm`, fixed build stamps and `SOURCE_DATE_EPOCH`.
- `llvm-strip` the result.

Picrunch is a separate local image optimiser that already runs these modules with wazero. Its workflow at `.github/workflows/wasi.yml` builds them and is the reference recipe. Reuse it with attribution.

Commit the stripped `cjpeg.wasm` under `internal/wasm/` so a fresh clone can build offline and `go install …@latest` works (ADR 0002). Record its SHA-256 and the pinned sources in `internal/wasm/README.md`. CI rebuilds the module from the pinned sources and fails on any hash difference.

The picrunch reference `cjpeg.wasm` build has PNG support disabled. That is acceptable because the Go wrapper decodes PNG and feeds PPM. Do not rebuild MozJPEG with libpng unless a measured reason appears.

`jpegtran.wasm` is deferred to version 0.2.0 (tracked in issue `#1`). The same workflow can build it for the later lossless mode.

## Cross-platform builds

| OS | Architectures | Notes |
|---|---|---|
| Linux | amd64, arm64 | Static binary, works on glibc and musl. |
| macOS | amd64, arm64 | Separate binaries. Universal binary optional later. |
| Windows | amd64 | Five targets total; `windows/arm64` deferred. |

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

This project uses the **MIT** licence (`Copyright (c) 2026 charlesroper`). MozJPEG, wazero, pflag and wasi-libc keep their own licences.

Ship:

- `LICENSE` (MIT) for this project.
- `THIRD_PARTY_NOTICES` with MozJPEG (IJG / BSD-3 / zlib), wazero (Apache-2.0), pflag (BSD-3-Clause) and wasi-libc / wasi-sdk (Apache-2.0 with LLVM Exception + MIT/BSD) notices.
- The MozJPEG, wasi-sdk and CMake source URLs and versions used for the wasm build.

## Security

- The wasm module is trusted and embedded. There is no runtime download and no `--wasm` CLI override.
- The WASI sandbox mounts zero host directories (stdin and stdout only).
- No network access is available to the module.
- Release checksums let users verify downloads.
- Fuzz the marker parser before version 1.
- Treat image dimensions and memory use as untrusted input: enforce a fixed 100 MP cap via `image.DecodeConfig` before decoding (exit code 2 on violation).

## Risks and trade-offs

| Risk | Impact | Mitigation |
|---|---|---|
| WebAssembly is slower than native MozJPEG | Longer encodes, especially for large images | Benchmark 24 MP in milestone 2; gate is ≤ 3× native `cjpeg` 4.1.1 (ADR 0001). Document timings in README. |
| Binary size grows with wazero | Larger download | Measure a stripped build. Accept a few MB if it buys portability. |
| Metadata handling is complex | Data loss or wrong colours | Preserve APP1/APP2/APP13 + PNG `iCCP`/`eXIf`, exclude APP14, test fixtures, `--strip` is explicit. |
| macOS Gatekeeper and Windows SmartScreen warn | Users may distrust the binary | Sign and notarise later, or document the warnings. |
| WebAssembly build is not reproducible | Supply-chain risk | Pin sources, commit module, fail CI on any rebuild hash mismatch (ADR 0002). |
| Windows file overwrite and permissions | Encode or rename failures | No WASI host mounts (ADR 0003); handle Windows overwrite-on-rename for `--force` and `chmod` temp files to `0644`. |
| Mixed colour profiles | Wrong colours | Preserve ICC and do not convert pixels. |

## Open decisions for review (resolved)

1. **wazero + embedded `cjpeg.wasm`:** Yes, with a ≤ 3× native 24 MP benchmark gate in milestone 2 (`docs/adr/0001-embedded-wasm-via-wazero.md`).
2. **Temp-file staging vs stdin/stdout:** In-memory WASI stdin/stdout, no host mounts (`docs/adr/0003-stdin-stdout-no-mounts.md`); stdin with omitted `-o` writes to stdout with a TTY guard.
3. **`pflag` vs stdlib `flag`:** `spf13/pflag` (consistent `--version`, flags anywhere). Dependency policy added to `AGENTS.md`.
4. **Defaults:** Quality `85`, progressive, `4:2:0`; reject `--progressive` + `--baseline` together.
5. **Metadata in v1:** Preserve JPEG `APP1`/`APP2`/`APP13` (exclude `APP14`) and PNG `iCCP`/`eXIf`, with auto-orient on `--strip`.
6. **Commit wasm module:** Yes, with strict CI rebuild hash verification (`docs/adr/0002-commit-the-wasm-module.md`).
7. **Windows arm64:** Out of scope for v0.1.0 (5 targets total).
8. **Project licence:** MIT (`THIRD_PARTY_NOTICES` includes `wasi-libc`).
9. **Name:** Confirmed as `charlesroper/mozjpeg-cli` and binary `mozjpeg`.
10. **`jpegtran` lossless mode:** Deferred to v0.2.0 (tracked in issue `#1`).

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
- CI rebuilds the wasm module from pinned sources and fails if the SHA-256 differs from the checked-in copy.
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
