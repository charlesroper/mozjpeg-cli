# mozjpeg-cli

`mozjpeg` encodes PNG, JPEG and binary PPM/PGM images to JPEG with MozJPEG.
The MozJPEG encoder runs as WebAssembly inside the Go process, so one
executable works on Linux, macOS and Windows without cgo or a separate
runtime. Release archives are published for six platforms: Linux amd64 and
arm64, macOS amd64 and arm64, Windows amd64, and Android arm64 (for Termux).

This is an unofficial project. It is not affiliated with Mozilla or the
upstream MozJPEG project.

## Why this exists

Native MozJPEG is a C program. Normal use means installing a native binary
or shared library that matches your operating system and CPU. That download
may not exist for your platform. Each machine then needs its own install
and updates.

This tool removes that step. The MozJPEG `cjpeg` encoder is compiled to
WebAssembly. The Go program embeds that module and runs it inside its own
process. You download one executable for your platform. You need no native
library and no runtime install. A `go install` build needs no `cgo`. The
same encoder bytes run everywhere, so output is identical on every
platform (see Performance).

The trade-off is speed. Encoding through WebAssembly took about 3x as long
as native `cjpeg` in the 24 MP tests. Use this tool when one simple
download matters more than encode speed. Use a native MozJPEG build when
speed matters more, for example for very large numbers of images.

On Android, the tool runs under Termux on arm64 — both bare Termux and a
proot Linux environment (our development and benchmark device). Use the
android/arm64 archive for bare Termux, or linux/arm64 under proot. Bare
Termux encoding is functional but very slow (a 1920px photo took about
170 seconds there, versus about 5 seconds under proot), so use the proot
build for real work.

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

   On Windows, determine the hash of the `.tar.gz` file in PowerShell:

   ```powershell
   Get-FileHash .\mozjpeg-v0.1.0-windows-amd64.tar.gz -Algorithm SHA256
   ```

   Compare the hash with the matching line in `checksums.txt`.
3. Extract the archive. Each archive contains the binary (`mozjpeg`, or
   `mozjpeg.exe` on Windows) plus `README.md`, `LICENSE` and
   `THIRD_PARTY_NOTICES`.
4. Run the binary, for example `./mozjpeg --version`.

WARNING: The release binaries are not code-signed or notarised. macOS
Gatekeeper and Windows SmartScreen may warn when you run them for the first
time.

### Go install

If you have Go installed, install the latest version with:

```bash
go install github.com/charlesroper/mozjpeg-cli@latest
```

Go places the binary in your Go bin directory (`~/go/bin` by default) under
the name `mozjpeg-cli`, taken from the module path. Make sure that directory
is on your `PATH`, then verify the installation with `mozjpeg-cli --version`.
Release and source builds name the binary `mozjpeg` explicitly. The embedded
`cjpeg.wasm` module is committed to the repository, so this build works
offline.

### Build from source

Clone the repository and build with the Go toolchain named in `go.mod`:

```bash
git clone https://github.com/charlesroper/mozjpeg-cli.git
cd mozjpeg-cli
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
`mozjpeg --help` for the full flag list. The flags are:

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
| `--force` | off | Overwrite an existing output file. |
| `--version` | | Print tool, MozJPEG, wazero and wasm versions, then exit. |
| `-h`, `--help` | | Print usage, then exit. |

### Behaviour

- If you omit `--output`, a non-JPEG input replaces its extension with
  `.jpg`. A JPEG input becomes `<base>.mozjpeg.jpg`, so the source file is
  never the output by default.
- `mozjpeg` refuses to overwrite an existing output file, and refuses an
  output path that resolves to the input path, unless you pass `--force`.
- Use `-` as the input to read stdin. With `-` input and no `--output`,
  `mozjpeg` writes the JPEG to stdout. It refuses to write binary JPEG to
  a terminal.
- Metadata is preserved by default. Preserved JPEG segments are `APP1`
  (EXIF and XMP), `APP2` (ICC profile) and `APP13` (IPTC). PNG `iCCP` and
  `eXIf` chunks are converted to JPEG segments. Source `APP0` (JFIF) and
  `APP14` (Adobe) segments are never copied. `--strip` drops all metadata
  and applies any EXIF orientation to the pixels before encoding.
- Transparent pixels are flattened onto the `--background` colour, because
  JPEG has no alpha channel.
- Exit codes: `0` on success, `1` for a usage error, and `2` for a read,
  decode, encode or write error.

## Defaults

The default encode is quality `85`, progressive JPEG and `4:2:0` chroma
subsampling. These defaults suit photographic web images. Pass
`--sample 4:4:4` for text or line art, and lower `--quality` for smaller
files.

## Performance

The release gate measured a 24 megapixel encode (6000x4000, quality 85)
against native `cjpeg` 4.1.1 built without SIMD. In one quiet run the
minimum times were 10.52 s (wasm) and 3.58 s (native), a ratio of 2.94x. A
second quiet run gave 3.58x because of one outlier native sample. The
median ratio across all pairs was about 3.1x. The device was a Galaxy A16
(linux/arm64) under Termux/proot, a weak floor case. Screen state was not
recorded. Both paths produced byte-identical output. See
[docs/benchmark-24mp.md](docs/benchmark-24mp.md) for the conditions and
per-sample data.

## Known limitations

- Inputs are limited to PNG, JPEG and binary PPM/PGM. WebP, AVIF, BMP,
  TIFF and HEIC inputs are rejected. There is no resizing, cropping,
  quality search or batch folder processing.
- CMYK and YCCK JPEG inputs (four components) are rejected. Pixel values
  are never converted between colour spaces, so an ICC profile is preserved
  verbatim and the pixels are passed through unchanged.
- Inputs over 100 megapixels are rejected before decoding. 16-bit PNGs are
  downconverted to 8-bit, with a warning on stderr.
- PNG chunks that have no JPEG equivalent (such as text, time or resolution
  chunks) warn on stderr and are not carried into the output.
- The release binaries are unsigned and not notarised, so macOS Gatekeeper
  and Windows SmartScreen may warn on first run.
- Lossless JPEG transforms (`jpegtran` mode) are planned for version 0.2.0
  (issue #1) and are not part of this release.

## Development

Run the test suite with `go test ./...`. The suite includes unit and
integration tests through the CLI. It also includes a golden SHA-256 test
that locks the encoder output for a fixed 32x32 fixture at quality 85
(`TestGolden32x32Q85` in `golden_test.go`). A black-box smoke test builds
the binary and runs it as a subprocess (`TestBinarySmoke` in
`smoke_test.go`). CI runs the suite, `go vet ./...` and a
`gofmt` check on Linux, macOS and Windows, and fuzzes the metadata parsers
on Linux.

If an intentional MozJPEG or wazero upgrade changes the encoder output,
regenerate the golden hash and review the change:

```bash
go test -run TestGolden32x32Q85 -update .
```

See `internal/wasm/README.md` for the pinned wasm sources and the rebuild
procedure. Version tags (`v*`) trigger the release workflow, which
cross-compiles the five platform binaries, builds the archives and
`checksums.txt`, and publishes the release.

## Licence

MIT. See [LICENSE](LICENSE). Third-party software is listed in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). This software is based in part
on the work of the Independent JPEG Group.
