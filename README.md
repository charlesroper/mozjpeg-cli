# mozjpeg-cli

A portable MozJPEG encoder in a single Go executable. The MozJPEG encoder runs as WebAssembly inside the Go process, so the same encoder works on Linux, macOS and Windows without cgo or a separate runtime.

This is an unofficial project. It is not affiliated with Mozilla or the upstream MozJPEG project.

## Status

Tracer bullet implemented (#4): Go module builds offline with the embedded `cjpeg.wasm`, and binary PPM/PGM inputs encode to JPEG through the in-memory wazero runner. The full CLI contract (PNG/JPEG decoding, flags, metadata) follows in later tickets; no release exists yet.

The 24 MP benchmark gate (ADR 0001, ≤ 3× native) provisionally measured 3.47–4.01× on a shared linux/arm64 machine; a quiet-machine rerun and ADR decision are tracked in #9 — see [docs/benchmark-24mp.md](docs/benchmark-24mp.md).

## Working name

Repository: `mozjpeg-cli`. Binary: `mozjpeg`.

The name is provisional until the plan review is complete.
