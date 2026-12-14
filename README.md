# mozjpeg-cli

A portable MozJPEG encoder in a single Go executable. The MozJPEG encoder runs as WebAssembly inside the Go process, so the same encoder works on Linux, macOS and Windows without cgo or a separate runtime.

This is an unofficial project. It is not affiliated with Mozilla or the upstream MozJPEG project.

## Status

Tracer bullet implemented (#4): Go module builds offline with the embedded `cjpeg.wasm`, and binary PPM/PGM inputs encode to JPEG through the in-memory wazero runner. The full CLI contract (PNG/JPEG decoding, flags, metadata) follows in later tickets; no release exists yet.

The 24 MP benchmark gate (ADR 0001, ≤ 3× native) straddles the gate on a Galaxy A16 in quiet interleaved runs (2.94× pass and 3.58× fail; median pair ≈3.1×) and is accepted as the floor case (#9) — see [docs/benchmark-24mp.md](docs/benchmark-24mp.md).

## Working name

Repository: `mozjpeg-cli`. Binary: `mozjpeg`.

The name is provisional until the plan review is complete.
