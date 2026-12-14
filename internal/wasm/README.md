# Embedded cjpeg.wasm

`cjpeg.wasm` is the stripped MozJPEG `cjpeg` encoder compiled to WASI
Preview 1 and committed to the repository (ADR 0002), so a fresh clone
builds offline and `go install …@latest` works. The Go code in this
package will embed it (ticket #4).

SHA-256 of the committed module:

```
5f1af946929990d4ac800667287f757b7ddfb0ee5e6b7930b7544fb4125a9af6  cjpeg.wasm
```

## Verifying guest behaviour

Verify guest behaviour through the Go test seams rather than ad-hoc
WASI runtimes: `TestEncodePPMOverNonSeekableStdin` and
`TestEncodePGMOverNonSeekableStdin` in `wasm_test.go` (non-seekable
stdin, ADR 0003), and `TestRunAcceptsHeaderEdgeCases` in the root
`main_test.go` (header comments, CRLF separators, 16-bit maxval).

Two guest stdin conditions apply:

- The stream must start at the `P6` or `P5` magic. Leading
  whitespace or `#` comments make the guest reject the stream, so
  the wrapper slices PNM input at the magic before it encodes.
- The guest reads no PNG or JPEG bytes: PNG support is off at build
  time (`PNG_SUPPORTED=OFF`; see Provenance), and cjpeg encodes
  from PPM/PGM input only.

## cjpeg switches used by the wrapper

The wrapper (`cjpegArgs` in the root `main.go`) passes these switches:

| Wrapper flag | cjpeg switch |
| --- | --- |
| `-q`, `--quality` | `-quality N` |
| `--progressive` (default) | `-progressive` |
| `--baseline` | `-baseline` |
| `--grayscale` | `-grayscale` |
| `--sample 4:2:0` | `-sample 2x2` |
| `--sample 4:2:2` | `-sample 2x1` |
| `--sample 4:4:4` | `-sample 1x1` |

`-sample` takes HxV sampling factors for the first component. It does not take `4:2:0` names. Without `-sample`, the module defaults to `2x1` sampling. The wrapper therefore always passes `-sample`.

For tests (`parseSOF` in the root `main_test.go`): baseline output uses start-of-frame marker `FFC0` and progressive output uses `FFC2`. The first component sampling byte is `0x22` for `4:2:0`, `0x21` for `4:2:2` and `0x11` for `4:4:4`.

## Provenance

Recipe reused with attribution from picrunch's
`.github/workflows/wasi.yml` (`mozjpeg` job) on
`charlesroper/picrunch`, which publishes a `cjpeg.wasm` built by the same
recipe; the hash above matches picrunch's published module byte for byte.

| Input | Version | Download URL | SHA-256 |
| --- | --- | --- | --- |
| MozJPEG | `v4.1.1` | `https://github.com/mozilla/mozjpeg/archive/refs/tags/v4.1.1.tar.gz` | `66b1b8d6b55d263f35f27f55acaaa3234df2a401232de99b6d099e2bb0a9d196` |
| wasi-sdk | `35.0` (release `wasi-sdk-35`) | `https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-35/wasi-sdk-35.0-<arch>-linux.tar.gz` | x86_64: `92848e3c1e3ba924d88489232ab916af7e7ff143ae9dd5f0e437ee0ba4e88d72`; arm64: `9f80f1cf1a9fcbcd205a9ac1f0a73b3e979b1f21a91838969429a4fd6401c76d` |
| CMake | `3.31.9` | `https://cmake.org/files/v3.31/cmake-3.31.9-linux-<arch>.tar.gz` | x86_64: `312d78e0b7c5c9b4a97a87a46c3e525aa84895fe8135c238c4616bba73dc9518`; aarch64: `09b7127b09e3d3ed5fa894f4e59f6a01112f267da6acc4249e46dba97b14afcb` |

`<arch>` follows the build host: `x86_64`/`x86_64` or `arm64`/`aarch64`.
The exact archive URLs are:

- `https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-35/wasi-sdk-35.0-x86_64-linux.tar.gz`
- `https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-35/wasi-sdk-35.0-arm64-linux.tar.gz`
- `https://cmake.org/files/v3.31/cmake-3.31.9-linux-x86_64.tar.gz`
- `https://cmake.org/files/v3.31/cmake-3.31.9-linux-aarch64.tar.gz`
- `https://github.com/mozilla/mozjpeg/archive/refs/tags/v4.1.1.tar.gz`
The x86_64 pins match picrunch's; the arm64 pins are the wasi-sdk GitHub
release asset digest and cmake.org's `cmake-3.31.9-SHA-256.txt` entry.
Both host builds produce the same `cjpeg.wasm` hash above.

Build settings:

- CMake target: `cjpeg-static`
- `-DCMAKE_TOOLCHAIN_FILE=<wasi-sdk>/share/cmake/wasi-sdk-p1.cmake`
- `-DCMAKE_BUILD_TYPE=Release -DBUILD=wasm`
- `-DWITH_SIMD=OFF -DENABLE_SHARED=OFF -DPNG_SUPPORTED=OFF -DWITH_TURBOJPEG=OFF`
- `SOURCE_DATE_EPOCH=1660521600`
- `llvm-strip` applied to the result (removes build-path bytes)

`PNG_SUPPORTED=OFF` is deliberate: the Go wrapper decodes PNG itself and
feeds `cjpeg` PPM over stdin (ADR 0003). `jpegtran.wasm` is deferred to
v0.2.0 (issue #1).


## Rebuilding

Linux hosts only (the pinned toolchains are the linux archives):

```sh
./internal/wasm/build.sh /path/to/work-dir internal/wasm/cjpeg.wasm
sha256sum internal/wasm/cjpeg.wasm
```

`build.sh` downloads the three pinned archives into the work directory,
verifies each SHA-256, builds, strips, and prints the resulting hash.
CI (`.github/workflows/wasm.yml`) runs the same script and fails if the
rebuilt hash differs from the committed module.
