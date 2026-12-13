# Commit the built cjpeg.wasm and verify it by rebuild

The embedded module (ADR 0001) has to exist at `go build` time. We commit the stripped `cjpeg.wasm` under `internal/wasm/` with its SHA-256 and pinned sources, so a fresh clone builds offline and `go install …@latest` works. CI rebuilds it from the pinned MozJPEG, wasi-sdk and CMake sources and fails on any hash difference; the picrunch recipe is already byte-stable, so there is no checksum-only fallback.

## Considered Options

- **Build in CI only**: keeps binaries out of git, but breaks `go install` and plain local builds.
- **Download from picrunch releases at build time**: no build job here, but couples this repo to another project's release cadence. picrunch itself chose not to commit modules (its ADR 0002) because it downloads them at runtime; this tool embeds them, so the trade-off differs.
