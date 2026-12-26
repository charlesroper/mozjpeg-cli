# Run MozJPEG as embedded WebAssembly through wazero

*Status: The runtime choice (`wazero`) is superseded by [ADR 0005](0005-wazy-wasm-runtime.md); embedding MozJPEG as WASI Preview 1 modules and keeping `CGO_ENABLED=0` remain in force.*

The tool's reason to exist is one download per platform that needs no runtime, shared library or C toolchain, and that gives the same encoder output everywhere. We therefore compile MozJPEG's `cjpeg` to WASI Preview 1, embed the module in the Go binary, and run it with wazero, so builds stay `CGO_ENABLED=0` and every platform executes byte-identical encoder code. We accept slower encodes than native MozJPEG; we revisit this if a 24 MP encode in milestone 2 takes more than 3× as long as native `cjpeg` 4.1.1 on the same machine with the same settings.

## Considered Options

- **Native MozJPEG through cgo**: fastest, but needs a C toolchain and a separate build for every OS and CPU, which is the problem this tool exists to remove.
- **Go wrapper around bundled native `cjpeg` binaries**: fast, but means building and signing six native binaries, with possible output differences between platforms.
