# mozjpeg-cli

`mozjpeg` encodes PNG, JPEG and binary PPM/PGM images to JPEG with
MozJPEG, and losslessly transforms existing JPEGs with its `tran`
subcommand. The MozJPEG encoder runs as WebAssembly inside the Go
process, so one executable works on Linux, macOS and Windows without
`cgo` or a separate runtime. Release archives are published for five
platforms: Linux amd64 and arm64, macOS amd64 and arm64, and Windows
amd64.

This is an unofficial project. It is not affiliated with Mozilla or the
upstream MozJPEG project.

## Why this exists

Native MozJPEG is a C program. Normal use means installing a native binary
or shared library that matches your operating system and CPU. That download
may not exist for your platform. Each machine then needs its own install
and updates.

This tool removes that step. The MozJPEG `cjpeg` encoder is compiled to
WebAssembly. The Go program embeds that module and runs it inside its own
process. You download one executable for your platform.

You need no native library and no runtime install. A `go install` build
needs no `cgo`. The same encoder bytes run everywhere, so output is
identical on every platform (see Performance).

The trade-off is speed. Encoding through WebAssembly took under twice as
long as native `cjpeg` (`WITH_SIMD=OFF`) in the 24 MP tests (1.72x–1.92x),
and lossless `tran` transforms took 1.41x–1.49x. Use this tool when one
download matters more than encode speed. Use a native MozJPEG build when
maximum throughput matters, for example for large numbers of images.

## Install

### Release archive

1. Download the archive for your platform from the
   [releases page](https://github.com/charlesroper/mozjpeg-cli/releases),
   for example `mozjpeg-v0.1.0-linux-amd64.tar.gz`.
2. Verify the download against `checksums.txt`:

   ```bash
   # Linux
   sha256sum -c checksums.txt
   # macOS
   shasum -a 256 -c checksums.txt
   ```

   On Windows, compare the output of this PowerShell command with the
   matching line in `checksums.txt`:

   ```powershell
   Get-FileHash .\mozjpeg-v0.1.0-windows-amd64.tar.gz -Algorithm SHA256
   ```

3. Extract the archive. Each archive contains the binary (`mozjpeg`, or
   `mozjpeg.exe` on Windows) plus `README.md`, `LICENSE` and
   `THIRD_PARTY_NOTICES`.

WARNING: If macOS Gatekeeper or Windows SmartScreen warns on first run,
approve the binary. The release binaries are not code-signed or notarised.

4. Run the binary, for example `./mozjpeg --version`.

### Go install

If you have Go installed, install the latest version with:

```bash
go install github.com/charlesroper/mozjpeg-cli@latest
```

Go places the binary in your Go bin directory (`~/go/bin` by default) under
the name `mozjpeg-cli`, taken from the module path. If that directory is not
on your `PATH`, add it. Verify the installation with
`mozjpeg-cli --version`.

Release and source builds name the binary `mozjpeg` explicitly. The embedded
`cjpeg.wasm` and `jpegtran.wasm` modules are committed to the repository, so
this build works offline.

### Build from source

1. Clone the repository:

   ```bash
   git clone https://github.com/charlesroper/mozjpeg-cli.git
   cd mozjpeg-cli
   ```

2. From the repository directory, build with the Go toolchain named in
   `go.mod`:

   ```bash
   CGO_ENABLED=0 go build -trimpath -o mozjpeg .
   ```

## Usage

```bash
# Encode a PNG file at quality 85
mozjpeg -q 85 -o banner.jpg banner.png

# Write JPEG to stdout
mozjpeg -o - input.png > output.jpg

# Read the input from stdin
cat photo.png | mozjpeg - > photo.jpg
```

Supported inputs are PNG, JPEG and binary PPM (P6) or PGM (P5). The output
is always JPEG. Flags may appear before or after the input path. Run
`mozjpeg --help` for the full flag list.

| Flag | Default | Purpose |
| --- | --- | --- |
| `-q`, `--quality` | `85` | JPEG quality, from 1 to 100. |
| `-o`, `--output` | derived (see below) | Output JPEG path, or `-` for stdout. |
| `--progressive` | on | Write a progressive JPEG. |
| `--baseline` | off | Write a baseline JPEG instead. Cannot be combined with `--progressive`. |
| `--sample` | `4:2:0` | Chroma subsampling: `4:2:0`, `4:2:2` or `4:4:4`. |
| `--grayscale` | off | Encode a grayscale JPEG. |
| `--background` | `#ffffff` | Colour (`#rrggbb`) used to flatten transparency. |
| `--strip` | off | Drop all metadata. EXIF orientation is applied to the pixels first. |
| `--force` | off | Overwrite an existing output file or the input file. |
| `--version` | | Print the tool, MozJPEG, wazy and Go versions, the `cjpeg.wasm` and `jpegtran.wasm` SHA-256 hashes and the OS/arch, then exit. |
| `-h`, `--help` | | Print usage, then exit. |

### Behaviour

- If you omit `--output`, `mozjpeg` replaces a non-JPEG input's extension
  with `.jpg`. A JPEG input becomes `<base>.mozjpeg.jpg`, so the source file
  is never the output by default.
- `mozjpeg` refuses to overwrite an existing output file, and refuses an
  output path that resolves to the input path, unless you pass `--force`.
- Use `-` as the input to read stdin. With `-` input and no `--output`,
  `mozjpeg` writes the JPEG to stdout. It refuses to write a binary JPEG
  to a terminal.
- Metadata is preserved by default. Preserved JPEG segments are `APP1`
  (EXIF and XMP), `APP2` (ICC profile) and `APP13` (IPTC). PNG `iCCP` and
  `eXIf` chunks are converted to JPEG segments. Source `APP0` (JFIF) and
  `APP14` (Adobe) segments are never preserved.
- `--strip` drops all metadata and applies any EXIF orientation to the
  pixels first.
- `mozjpeg` flattens transparent pixels onto the `--background` colour
  because JPEG has no alpha channel.
- Exit codes: `0` on success, `1` for a usage error and `2` for a read,
  decode, encode or write error.

### Transform a JPEG with `tran`

`mozjpeg tran` performs a lossless transform on a finished JPEG. It
rearranges the stored blocks or metadata without decoding and
re-encoding the image, so the pixels are not recompressed. Name at
least one operation: a bare `tran` is a usage error. You can combine
operations in one invocation. Run `mozjpeg tran --help` for the full
flag list.

```bash
# Re-pack a baseline JPEG as progressive (pixels unchanged)
mozjpeg tran --progressive -o web.jpg photo.jpg

# Rotate clockwise by 90, 180 or 270 degrees
mozjpeg tran --rotate 90 -o upright.jpg photo.jpg

# Flip: horizontal mirrors left-right, vertical mirrors top-bottom
mozjpeg tran --flip horizontal -o mirrored.jpg scan.jpg

# Crop to a block-aligned WxH+X+Y rectangle in stored-image coordinates
mozjpeg tran --crop 640x480+160+160 -o cropped.jpg photo.jpg

# Strip all metadata
mozjpeg tran --strip -o shared.jpg photo.jpg

# Combine operations, for example rotate and strip in one pass
mozjpeg tran --rotate 90 --strip -o upright.jpg phone.jpg
```

- The input must be JPEG by content, not by file name. PNG, PPM and
  other formats are rejected. Baseline, progressive, grayscale and
  CMYK JPEGs are accepted.
- If you omit `--output`, `mozjpeg tran` writes `<base>.tran.jpg`
  alongside the input, so the source file is never the output by
  default. It refuses to overwrite an existing output, or an output
  that is the input file, unless you pass `--force`.
- Use `-` as the input to read stdin. With `-` input and no
  `--output`, the JPEG is written to stdout, as it is with `-o -`.
  `mozjpeg tran` refuses to write a binary JPEG to a terminal.
- Metadata is preserved by default, including EXIF, ICC profile and
  comments. `--strip` drops all metadata. Unlike encode mode,
  `--strip` in tran mode does not apply EXIF orientation to the
  pixels, because the pixels are never decoded.
- Crop is block-aligned only: `x`, `y`, width and height must each
  align to the image's MCU block grid, and a misaligned rectangle is
  rejected before any output is written. There is no imperfect crop.
  Coordinates refer to the stored image from its top-left corner, and
  the crop is applied before any rotate or flip, whatever order the
  flags are in.
- When `--rotate` and `--flip` are combined, the image is rotated
  first and then flipped.
- Rotate or flip on dimensions that are not block-grid multiples
  can leave edge pixels not exactly rearranged.
- After a rotate or flip, a non-1 EXIF orientation tag is reset to 1
  (an orientation reset), preserving the rest of the EXIF, so viewers
  do not apply the stale tag a second time. Crop, progressive re-pack
  and strip on their own never reset it.
- Exit codes: `0` on success, `1` for a usage error (bad flag values,
  no operation, misaligned crop) and `2` for an input or processing
  failure.

## Defaults

The default encode is quality `85`, progressive JPEG and `4:2:0` chroma
subsampling. These defaults suit photographic web images. Pass
`--sample 4:4:4` for text or line art. Lower `--quality` for smaller files.

## Performance

With the `wazy` runtime, persistent on-disk compilation caching (stored under
`<os.UserCacheDir()>/mozjpeg/wasm-cache`, falling back silently to in-memory
compilation if unavailable) and fast pixel-flattening paths, dual-architecture
interleaved benchmarks on hosted GitHub Actions runners (`ubuntu-24.04`
`amd64`, Xeon 6973P-C; `ubuntu-24.04-arm` `arm64`; headless, six rounds,
`p = 0.002`) measured:

- **24 MP PPM encode (`-q 85`, vs native MozJPEG 4.1.1 `WITH_SIMD=OFF`):**
  1.767s vs 0.918s on `amd64` (**1.92x**), and 1.844s vs 1.071s on `arm64`
  (**1.72x**).
- **3 MP `tran` transforms (vs native `jpegtran` 4.1.1):** 550.5ms vs 383.8ms
  (`--progressive`, **1.43x**) and 604.7ms vs 429.3ms (`--rotate 90`,
  **1.41x**) on `amd64`; 541.3ms (**1.49x**) and 591.6ms (**1.48x**) on
  `arm64`.
- **Warm small-image CLI startup (256x256):** 27.5ms encode / 22.5ms `tran`
  on `amd64`, and 27.7ms / 21.9ms on `arm64` (84–87% faster than `v0.2.0`).
- **Overall speedup vs `v0.2.0` (`wazero`):** 62.9% lower wall-time geomean
  on `amd64` and 66.4% lower on `arm64`, with ~49% lower peak RSS and
  byte-identical output across every workload.

See [docs/benchmark-wazy.md](docs/benchmark-wazy.md) for full conditions,
per-lever experiment results and every sample, and
[docs/benchmark-24mp.md](docs/benchmark-24mp.md) for the historical
`wazero` baseline.

## Known limitations

- Inputs are limited to PNG, JPEG and binary PPM/PGM. WebP, AVIF, BMP,
  TIFF and HEIC inputs are rejected. `mozjpeg` does not resize, search
  for a quality setting or process folders in batch. Cropping is
  available only as a block-aligned `tran` operation, not in encode mode.
- CMYK and YCCK JPEG inputs (four components) are rejected in encode
  mode (`tran` accepts them). Pixel values are never converted between
  colour spaces: `mozjpeg` preserves an ICC profile verbatim and passes
  the pixels through unchanged.
- `mozjpeg` rejects inputs over 100 megapixels before it decodes them. It
  downconverts 16-bit PNGs to 8-bit and warns on stderr.
- Encoding warns on stderr about PNG chunks with no JPEG equivalent, such as
  text, time, resolution or colour chunks. `mozjpeg` omits them from the
  output.
- The release binaries are not code-signed or notarised, so macOS
  Gatekeeper and Windows SmartScreen may warn on first run.

## Development

Run the test suite with `go test ./...`. The suite includes unit and
integration tests through the CLI. It also includes a golden SHA-256 test
that locks the encoder output for a fixed 32x32 fixture at quality 85
(`TestGolden32x32Q85` in `golden_test.go`). A black-box smoke test builds
the binary and runs it as a subprocess (`TestBinarySmoke` in
`smoke_test.go`).

CI runs the suite, `go vet ./...` and a `gofmt` check on Linux, macOS and
Windows. It fuzzes the metadata parsers on Linux.

If an intentional MozJPEG or wazy upgrade changes the encoder output,
run this command to regenerate the golden hash:

```bash
go test -run TestGolden32x32Q85 -update .
```

Review the new hash before you commit it.

See `internal/wasm/README.md` for the pinned WebAssembly sources and the
rebuild procedure. Version tags (`v*`) trigger the release workflow. It
cross-compiles the five platform binaries, builds the archives, writes
`checksums.txt` and publishes the release.

## Licence

MIT. See [LICENSE](LICENSE). Third-party software is listed in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). This software is based in part
on the work of the Independent JPEG Group.
