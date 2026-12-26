<div align="center">

# mozjpeg-cli

Smaller, sharper JPEGs with Mozilla's MozJPEG – in one standalone executable for Linux, macOS and Windows.

[Quick start](#quick-start) &middot;
[Install](#install) &middot;
[Encode images](#encode-images) &middot;
[Lossless transforms](#lossless-transforms-tran) &middot;
[Performance](#performance) &middot;
[Licence](#licence)

[![CI status](https://img.shields.io/github/actions/workflow/status/charlesroper/mozjpeg-cli/go.yml?branch=main)](https://github.com/charlesroper/mozjpeg-cli/actions/workflows/go.yml)
[![Latest release](https://img.shields.io/github/v/release/charlesroper/mozjpeg-cli)](https://github.com/charlesroper/mozjpeg-cli/releases/latest)
[![MIT licensed](https://img.shields.io/github/license/charlesroper/mozjpeg-cli)](LICENSE)

</div>

---

[MozJPEG](https://github.com/mozilla/mozjpeg) is Mozilla's JPEG encoder. It produces smaller web JPEGs than standard JPEG encoders at the same visual quality, but installing it normally means compiling C code or tracking down platform-specific libraries.

`mozjpeg-cli` ships MozJPEG's encoder (`cjpeg`) and lossless transform tool (`jpegtran`) inside one self-contained `mozjpeg` executable. Download the binary for your system and run it – no C compiler, shared library or external runtime is required. This is an unofficial project and is not affiliated with Mozilla or upstream MozJPEG.

> [!TIP]
> **Need more than a single-file JPEG tool?** For a full-featured image optimiser that handles whole folders, multiple formats (PNG, JPEG, GIF, ICO and SVG) and modern WebP and AVIF variants, use [picrunch](https://github.com/charlesroper/picrunch).

## What `mozjpeg-cli` does

| Mode | Command | Accepted inputs | What it does | Default output |
| --- | --- | --- | --- | --- |
| Encode | `mozjpeg <file>` | PNG, JPEG, PPM/PGM | Compresses an image into a smaller web-ready JPEG | `<base>.jpg` (or `<base>.mozjpeg.jpg` for JPEG input) |
| Lossless transform | `mozjpeg tran <flags> <file>` | JPEG | Re-packs as progressive, rotates, flips, crops or strips metadata with no quality loss | `<base>.tran.jpg` |

Safe defaults prevent common JPEG mistakes:

- **Originals stay untouched:** omitting `--output` writes to a separate file, and `mozjpeg` refuses to overwrite existing files unless you pass `--force`. Every write is an atomic write (written to a temporary file first, then renamed), so an interrupted run never leaves a half-written JPEG.
- **Metadata and colour survive:** camera metadata (EXIF, XMP, IPTC) and colour profiles (ICC) are preserved by default unless you pass `--strip`.
- **Transparency and phone rotation behave predictably:** JPEG has no transparency, so transparent PNG areas are filled with `--background` (white by default) through alpha flattening. Under `--strip` in encode mode, orientation baking rotates the pixels to match any EXIF orientation tag first so phone photos stay upright.

## Quick start

Encode a PNG to a JPEG at the default quality (`85`):

```bash
mozjpeg hero.png
# writes hero.jpg
```

Recompress an existing JPEG at quality `80`:

```bash
mozjpeg -q 80 photo.jpg
# writes photo.mozjpeg.jpg
```

Rotate a JPEG 90 degrees clockwise with no quality loss, and strip all metadata:

```bash
mozjpeg tran --rotate 90 --strip -o upright.jpg phone.jpg
```

## Why WebAssembly (and when to use native MozJPEG instead)

Native MozJPEG is a C program that needs a separate build for each operating system and CPU. `mozjpeg-cli` compiles MozJPEG `4.1.1` (`cjpeg` and `jpegtran`) to WebAssembly, embeds both modules in the Go binary and runs them inside the process with [`wazy`](https://github.com/samyfodil/wazy). Every platform runs the exact same encoder code and produces identical output bytes.

The trade-off is speed. On a 24-megapixel image, encoding through WebAssembly takes `1.72x`–`1.92x` as long as native `cjpeg` (`WITH_SIMD=OFF`), and lossless transforms take `1.41x`–`1.49x`. Use `mozjpeg-cli` (WebAssembly) when one portable download and reproducible output matter most. Use native MozJPEG when raw speed on large batches matters most.

## Install

Prebuilt executables are published on [GitHub Releases](https://github.com/charlesroper/mozjpeg-cli/releases/latest) for five platforms: `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64` and `windows/amd64`.

### Download a release archive

1. Download the archive for your platform and `checksums.txt` from [GitHub Releases](https://github.com/charlesroper/mozjpeg-cli/releases/latest) (for example, `mozjpeg-v0.3.0-linux-amd64.tar.gz`).
2. Verify the SHA-256 checksum before you extract the archive:

   ```bash
   # Linux
   grep "mozjpeg-v0.3.0-linux-amd64.tar.gz$" checksums.txt | sha256sum -c -

   # macOS
   grep "mozjpeg-v0.3.0-darwin-arm64.tar.gz$" checksums.txt | shasum -a 256 -c -
   ```

   If you use Windows PowerShell, compare this hash against `checksums.txt`:

   ```powershell
   Get-FileHash .\mozjpeg-v0.3.0-windows-amd64.tar.gz -Algorithm SHA256
   ```

3. Extract the archive (which contains `mozjpeg` or `mozjpeg.exe`, `README.md`, `LICENSE` and `THIRD_PARTY_NOTICES`) into a directory on your `PATH`.

WARNING: Approve the binary if macOS Gatekeeper or Windows SmartScreen warns on first run. Release binaries are not code-signed or notarised.

4. Verify the installation:

   ```bash
   mozjpeg --version
   ```

### Install with Go

If you have Go installed (version in `go.mod`), run:

```bash
go install github.com/charlesroper/mozjpeg-cli@latest
```

Go installs the binary as `mozjpeg-cli` in your Go bin directory (`~/go/bin` by default). Add that directory to `PATH`, then verify with `mozjpeg-cli --version`. Both WebAssembly modules are committed to the repository, so Go builds work offline with no C compiler (`cgo` is not needed).

<details>
<summary>Build from source</summary>

1. Clone the repository:

   ```bash
   git clone https://github.com/charlesroper/mozjpeg-cli.git
   cd mozjpeg-cli
   ```

2. Compile a static `mozjpeg` executable:

   ```bash
   CGO_ENABLED=0 go build -trimpath -o mozjpeg .
   ```

</details>

## Encode images

By default, `mozjpeg` writes a progressive JPEG at quality `85` with `4:2:0` chroma subsampling (reduced colour resolution, which keeps photos small). Progressive JPEGs load smoothly on the web and are usually smaller than standard baseline JPEGs. Pass `--sample 4:4:4` for screenshots, UI graphics or sharp coloured text, and lower `-q` for smaller files.

Common encode tasks:

- Set a quality level and custom output path:

  ```bash
  mozjpeg -q 80 -o banner.jpg banner.png
  ```

- Keep sharp coloured text or UI edges with `4:4:4` subsampling:

  ```bash
  mozjpeg -q 90 --sample 4:4:4 -o diagram.jpg diagram.png
  ```

- Flatten a transparent PNG onto a dark background:

  ```bash
  mozjpeg --background '#111827' -o card.jpg logo.png
  ```

- Remove all metadata for the web (rotates pixels to match EXIF orientation first):

  ```bash
  mozjpeg --strip -o web.jpg camera.jpg
  ```

- Read from standard input and write to standard output in a shell pipeline:

  ```bash
  cat photo.png | mozjpeg - > photo.jpg
  ```

Flags may appear before or after the input path. Run `mozjpeg --help` to print the full usage summary.

### Encode flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `-q`, `--quality` | `85` | Set JPEG quality from `1` to `100`. |
| `-o`, `--output` | derived | Set the output JPEG path, or `-` for stdout. |
| `--progressive` | on | Write a progressive JPEG. |
| `--baseline` | off | Write a baseline JPEG instead. Cannot combine with `--progressive`. |
| `--sample` | `4:2:0` | Set chroma subsampling: `4:2:0` (photos), `4:2:2` or `4:4:4` (sharp text and UI). |
| `--grayscale` | off | Encode a grayscale JPEG. |
| `--background` | `#ffffff` | Set the `#rrggbb` background colour for transparent images (alpha flattening). |
| `--strip` | off | Remove all metadata and apply EXIF orientation to pixels first. |
| `--force` | off | Allow overwrite of an existing file or the input file. |
| `--version` | | Print tool, MozJPEG, `wazy`, Go, OS/arch and `.wasm` SHA-256 details, then exit. |
| `-h`, `--help` | | Print usage, then exit. |

### Encode rules

- If you pass `-` as input with no `--output`, `mozjpeg` writes the JPEG to stdout.
- If stdout is a terminal, `mozjpeg` refuses to write raw JPEG bytes and exits `1`.
- If the output path exists or resolves to the input path, `mozjpeg` refuses to overwrite it unless you pass `--force`.

<details>
<summary>Metadata, colour profiles and input format details</summary>

- **Supported inputs:** 8-bit and 16-bit PNG, RGB and grayscale JPEG, and binary PNM (`P6` PPM and `P5` PGM, passed through after validation). Format detection inspects file bytes, not the extension.
- **16-bit PNG:** downconverted to 8-bit with rounding; emits a warning on stderr.
- **Preserved segments (JPEG input):** `APP1` (EXIF and XMP), `APP2` (ICC profile) and `APP13` (IPTC). Source `APP0` (JFIF) and `APP14` (Adobe) segments are never copied so encoder framing and colour semantics stay valid.
- **Preserved chunks (PNG input):** `iCCP` (converted to JPEG `APP2`) and `eXIf` (converted to JPEG `APP1`). Uncarriable PNG chunks (such as text, time, resolution or colour chunks) trigger a stderr warning and are omitted.
- **Colour spaces:** pixel values are not converted between colour spaces; ICC profiles are preserved unchanged, and untagged inputs are treated as sRGB. CMYK and YCCK JPEGs are rejected in encode mode.
- **Pixel cap:** inputs above 100 megapixels are rejected before decode (exit `2`).

</details>

## Lossless transforms (`tran`)

`mozjpeg tran` edits an existing JPEG through a lossless transform. It rearranges stored JPEG blocks or metadata with no quality loss. Specify at least one operation; a bare `mozjpeg tran` exits `1`. You can combine operations in one command.

Common transform tasks:

- Re-pack a baseline JPEG as progressive with no quality loss:

  ```bash
  mozjpeg tran --progressive -o web.jpg photo.jpg
  ```

- Rotate clockwise by `90`, `180` or `270` degrees:

  ```bash
  mozjpeg tran --rotate 90 -o upright.jpg photo.jpg
  ```

- Mirror left-right or top-bottom:

  ```bash
  mozjpeg tran --flip horizontal -o mirrored.jpg scan.jpg
  ```

- Crop to a `WxH+X+Y` rectangle aligned to JPEG blocks:

  ```bash
  mozjpeg tran --crop 640x480+160+160 -o cropped.jpg photo.jpg
  ```

- Remove all metadata with no quality loss:

  ```bash
  mozjpeg tran --strip -o shared.jpg photo.jpg
  ```

- Combine rotate and strip in one command:

  ```bash
  mozjpeg tran --rotate 90 --strip -o upright.jpg phone.jpg
  ```

### Transform flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `--progressive` | off | Re-pack the JPEG as progressive. |
| `--rotate` | none | Rotate stored pixels clockwise by `90`, `180` or `270` degrees. |
| `--flip` | none | Flip stored pixels: `horizontal` or `vertical`. |
| `--crop` | none | Crop stored pixels to a `WxH+X+Y` rectangle aligned to JPEG blocks. |
| `--strip` | off | Remove all metadata (leaves EXIF orientation unchanged). |
| `-o`, `--output` | `<base>.tran.jpg` | Set the output JPEG path, or `-` for stdout. |
| `--force` | off | Allow overwrite of an existing file or the input file. |
| `-h`, `--help` | | Print `tran` usage, then exit. |

### Transform rules

- The input must be a JPEG by content (baseline, progressive, grayscale and CMYK JPEGs are accepted; PNG and PNM are rejected).
- When `--output` is omitted, `mozjpeg tran` writes `<base>.tran.jpg` beside the input. Standard input (`-`) and terminal output checks work the same way as encode mode.
- Metadata is preserved by default unless you pass `--strip`. Unlike encode mode, `tran --strip` never decodes pixels and does not perform orientation baking.
- After `--rotate` or `--flip` without `--strip`, `mozjpeg tran` performs an orientation reset. It sets any non-1 EXIF orientation tag to `1` and preserves all other EXIF fields, so viewers do not rotate the image twice.

<details>
<summary>Crop alignment and operation order</summary>

- **Block-aligned crop only:** `x`, `y`, width and height must align to the JPEG's block grid (MCU, typically 8 or 16 pixels, determined by chroma subsampling). Misaligned rectangles exit `1` before any file is written.
- **Operation order:** regardless of flag order, `--crop` applies first in stored-image coordinates, then `--rotate`, then `--flip`.
- **Non-multiple edge dimensions:** if JPEG dimensions are not multiples of the block grid, `--rotate` and `--flip` can leave edge pixels not cleanly rearranged.

</details>

## Exit codes

| Exit code | Meaning |
| --- | --- |
| `0` | Success. |
| `1` | Usage error (bad flags, invalid values, bare `tran`, misaligned crop or raw JPEG output to a terminal). |
| `2` | Runtime error (unreadable input, unsupported format, image above the 100-megapixel pixel cap, decode/encode/transform failure or refused overwrite). |

## Performance

On first run, `mozjpeg-cli` compiles its embedded WebAssembly modules with `wazy` and saves the compiled code under `<os.UserCacheDir()>/mozjpeg/wasm-cache` (falling back silently to memory if that folder is unavailable). Later runs reuse the cache and skip recompilation.

Measured on GitHub Actions Linux runners (`amd64` and `arm64`) over six interleaved rounds with identical SHA-256 output across every run:

| Workload (`-q 85` defaults) | `amd64` median | `arm64` median | vs native 4.1.1 (`amd64` / `arm64`) | vs `v0.2.0` (`wazero`) |
| --- | ---: | ---: | ---: | ---: |
| 24MP PPM encode (`6000x4000`) | `1.767s` | `1.844s` | `1.92x` / `1.72x` | `-44.3%` / `-48.8%` |
| 3MP PNG end-to-end encode (`2000x1504`) | `799.8ms` | `780.0ms` | – | `-43.0%` / `-50.9%` |
| 3MP JPEG end-to-end encode (`2000x1504`) | `841.9ms` | `837.6ms` | – | `-44.4%` / `-50.6%` |
| 3MP `tran --progressive` / `--rotate 90` | `550.5ms` / `604.7ms` | `541.3ms` / `591.6ms` | `1.43x` / `1.41x` (`amd64`); `1.49x` / `1.48x` (`arm64`) | `-42.7%` to `-43.3%` |
| Warm CLI startup (`256x256` encode / `tran`) | `27.5ms` / `22.5ms` | `27.7ms` / `21.9ms` | – | `-83.7%` to `-87.0%` |

Compared with `v0.2.0` (`wazero`), overall run time (geometric mean across all workloads) dropped `62.9%` on `amd64` and `66.4%` on `arm64`, and peak memory use (RSS) dropped `~49%`.

Run `51924927006` (`ubuntu-24.04` Xeon 6973P-C and `ubuntu-24.04-arm`, headless with no screen, `p = 0.002`, native comparator MozJPEG `4.1.1` built with `WITH_SIMD=OFF`). Read [the full dual-architecture benchmark report](docs/benchmark-wazy.md) for every per-sample timing, memory measurement and isolated experiment, or [the historical `wazero` 24MP report](docs/benchmark-24mp.md).

## What `mozjpeg-cli` does not do

- **No other image formats:** WebP, AVIF, BMP, TIFF and HEIC inputs are rejected.
- **No batch directories, resizing or quality search:** `mozjpeg-cli` processes one image per invocation. For whole folders, more image formats or WebP and AVIF variants, use [picrunch](https://github.com/charlesroper/picrunch).
- **No CMYK encoding or colour-space conversion:** CMYK JPEGs work in `tran` mode only.
- **No inputs above 100 megapixels:** rejected before decoding to keep memory use bounded.
- **No code signing yet:** release binaries are checksummed but not signed or notarised.

## Development

- Run the full test suite (includes output-hash tests `TestGolden32x32Q85` and `TestGoldenTranProgressive` in `golden_test.go`, plus CLI test `TestBinarySmoke` in `smoke_test.go`):

  ```bash
  go test ./...
  ```

- Run the race detector on Linux or macOS:

  ```bash
  go test -race ./...
  ```

- Regenerate golden hashes only after an intentional MozJPEG or `wazy` upgrade, then inspect the diff before commit:

  ```bash
  go test -run TestGolden -update .
  ```

CI runs `gofmt`, `go vet ./...`, builds and `go test` on Linux (`-race` plus six parser fuzz targets), macOS and Windows. For pinned WebAssembly sources and reproducible rebuild checks, read [internal/wasm/README.md](internal/wasm/README.md). Architecture decisions live in [docs/adr/](docs/adr/). Push a `v*` tag to trigger [.github/workflows/release.yml](.github/workflows/release.yml), which cross-compiles all five targets, writes `checksums.txt` and publishes the release.

## Licence

MIT – see [LICENSE](LICENSE). Third-party licences and source provenance are listed in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). This software is based in part on the work of the Independent JPEG Group.
