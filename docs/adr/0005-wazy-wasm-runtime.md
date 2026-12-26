# Adopt `wazy` and persistent disk compilation caching

*Supersedes the runtime choice in [ADR 0001](0001-embedded-wasm-via-wazero.md). Embedding MozJPEG as WASI Preview 1 modules and keeping `CGO_ENABLED=0` remain in force.*

We replace `github.com/tetratelabs/wazero` (`v1.10.1`) with `github.com/samyfodil/wazy` (`v0.10.0`) as the embedded WASI Preview 1 runtime, and persist compiled native machine code under `<os.UserCacheDir()>/mozjpeg/wasm-cache` with silent fallback to in-memory compilation if the cache directory cannot be used. In dual-architecture interleaved benchmarks against `v0.2.0` ([`docs/benchmark-wazy.md`](../benchmark-wazy.md), run `51924927006`), this cut overall wall time by 62.9% on `amd64` and 66.4% on `arm64`, cut peak RSS by ~49%, dropped warm CLI startup by 84–87%, and brought 24 MP encoding from ~3.4× down to 1.72–1.92× native MozJPEG 4.1.1 (`WITH_SIMD=OFF`) with 0.00% output drift. We stay strictly on the `wazero`-compatible API subset (keeping `wazy`'s default tiered compiler enabled, with no new CLI flags or environment variables) so rolling back to `wazero` remains a small, localised swap.

## Considered Options

- **Stay on `wazero v1.10.1`**: Rejected. `wazero` straddled or exceeded ADR 0001's 3× native 24 MP gate (`3.17–3.60 s` vs `0.92–1.07 s` native) and recompiled the embedded `.wasm` modules on every invocation (`138–213 ms` startup).
- **Disable `wazy` tiering (`WithTiering(false)`)**: Tested and rejected (run `51923767529`). Upfront optimisation of every function slowed cold CLI startup by 133–155% and increased cold peak RSS by 174–180% (`25 MiB` to `70 MiB`), while warm 3 MP and 24 MP workloads gained less than 3.2% because default tiering already caches hot optimised functions on disk. Leaving tiering at its default also preserves the `wazero`-compatible API subset.
- **Rebuild `cjpeg.wasm` and `jpegtran.wasm` with `-O3 -msimd128 -flto`**: Tested and rejected (runs `51924300388` and `51924305996`). Although it shrank both modules by 15–19% and sped up 24 MP encoding by 10.0% on `amd64`, emitting SIMD128 instructions pushed functions off `wazy`'s one-pass compiler at cold start, regressing cold startup by 102–197% wall time and 217–266% peak RSS. It also regressed `TranRotate90_3MP` on both architectures, gained only ~2% on `arm64` encodes and broke cross-host (`x86_64` vs `arm64`) `wasi-sdk-35` LTO reproducibility.
- **WebAssembly Relaxed SIMD (`-mrelaxed-simd`)**: Rejected without benchmarking. The WebAssembly specification allows architecture-dependent rounding under Relaxed SIMD, which would risk breaking cross-platform byte-identical output ([ADR 0001](0001-embedded-wasm-via-wazero.md)).
- **Binaryen `wasm-opt`**: Rejected based on `picrunch`'s Round 4 measurements, which showed no significant gain on `cjpeg` and regressions on `arm64`.
- **Keep compilation strictly in memory**: Rejected. Because `mozjpeg` is a single-invocation CLI, compiling from scratch on every run dominates small-image runtime. Persisting compiled code in the OS user cache directory cuts warm startup by 84–87% while falling back silently on read-only or sandboxed hosts.

## Consequences

- **Dependencies and licensing**: `go.mod` now requires `github.com/samyfodil/wazy v0.10.0` (Apache-2.0) and indirect `golang.org/x/sys v0.44.0` (BSD-3-Clause), both recorded in `THIRD_PARTY_NOTICES`. All five `CGO_ENABLED=0` release targets continue to build without cgo.
- **Pre-1.0 maturity risk**: `wazy` is pre-1.0 with a single primary maintainer. Staying on the `wazero`-compatible API subset limits any rollback to `go.mod`, `go.sum`, `internal/wasm/wasm.go`, `internal/wasm/wasm_test.go`, `--version` and docs.
- **Binary size**: Unstripped `go build -trimpath` binaries grow by ~3 MB (`9.08 MB` to `12.28 MB` on `linux/amd64`; `8.68 MB` to `11.61 MB` on `linux/arm64`).
- **Host cache files**: `mozjpeg` now writes compiled machine-code cache entries under `<os.UserCacheDir()>/mozjpeg/wasm-cache` (host-side only; the WASI sandbox still mounts zero host directories per [ADR 0003](0003-stdin-stdout-no-mounts.md)).
- **Domain glossary unchanged**: Runtime choice and internal compilation caching are implementation details, so `GLOSSARY.md` is unchanged.
