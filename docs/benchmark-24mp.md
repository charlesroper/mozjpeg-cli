# 24 MP benchmark (ADR 0001 gate)

Recorded 2026-12-13 from `Test24MPBenchmarkGate` (`benchmark_test.go`).
Reproduce with:

```sh
MOZJPEG_BENCHMARK_24MP=1 MOZJPEG_NATIVE_CJPEG=/path/to/cjpeg-static \
  go test -run Test24MPBenchmarkGate -v -count=1 .
```

Method: a synthetic 6000×4000 (24 MP) binary PPM (gradient plus XOR
pattern, so the encoder does real work), encoded at `-quality 85` with
MozJPEG defaults otherwise (progressive) in both paths — the embedded
`cjpeg.wasm` through wazero, and a native `cjpeg` 4.1.1 built on this
machine from the pinned tarballs in `internal/wasm/README.md`
(MozJPEG `66b1b8d6…`, CMake 3.31.9 aarch64 `09b7127b…`;
`-DCMAKE_BUILD_TYPE=Release -DWITH_SIMD=OFF -DENABLE_SHARED=OFF
-DPNG_SUPPORTED=OFF -DWITH_TURBOJPEG=OFF`, target `cjpeg-static`).
One warm-up encode each, then the minimum of 3 timed encodes. Both
outputs are byte-identical (915,223 bytes,
SHA-256 `56cfd717bee63d741276b23395cfabf7b90a2dd1c92566b806530ab16bb8afd1`),
so the timings are comparable. Machine: linux/arm64, 8 vCPUs, an
Android device under Termux/proot. The runs below used blocked
sampling (3 wasm encodes, then 3 native); the test now interleaves
wasm/native pairs with alternating order so load or thermal drift
hits both sides in the same window. The native comparator was built
`-DWITH_SIMD=OFF` to match the wasm recipe; a stock SIMD native build
would likely be faster, so this choice is conservative (it, if
anything, understates the ratio).

| Run | wasm (min of 3) | native 4.1.1 (min of 3) | Ratio |
| --- | --- | --- | --- |
| 1 | 16.66 s | 4.80 s | **3.47×** |
| 2 | 19.51 s | 4.86 s | **4.01×** |

## Verdict: provisional exceedance — quiet rerun needed (#9)

Both runs exceed the ≤ 3× gate, but they were measured on a shared
machine (other sessions running Chromium/Playwright workloads;
sustained encodes on a phone also risk thermal throttling, and
`/proc/loadavg` inside proot is a bind-mounted fake, so load was not
observable). Native time was stable (~4.8 s) while wasm time varied
(16.7–19.5 s), which is consistent with contention biasing the wasm
block. These numbers therefore do **not** establish that the gate
fails — nor that it passes. Tracked as #9: rerun the interleaved
test on an idle machine, then decide per ADR 0001 ("we revisit this
if a 24 MP encode in milestone 2 takes more than 3× as long") before
shipping v0.1.0. Options to consider at that point, none taken here:

- Amend ADR 0001 to accept ~3.5–4× on arm64 (absolute time is
  ~17–20 s for 24 MP), with an x86_64 measurement for comparison.
- Repeat the measurement on x86_64 — the wazero compiler backend
  differs per architecture, so this result may not transfer.
- Revisit encoder settings only as a product decision: any change
  (e.g. `-fastcrush`) changes output bytes and would need its own
  ticket; the gate must not be passed by quietly weakening settings
  in one path only.

The test is opt-in (`MOZJPEG_BENCHMARK_24MP=1`) because it needs a
native MozJPEG 4.1.1 binary and takes ~2 minutes; `go test ./...`
skips it.
