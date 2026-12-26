# 24 MP benchmark (ADR 0001 gate)

> Historical `wazero v1.10.1` baseline. For the current `wazy v0.10.0` + disk cache + `flattenToPNM` dual-architecture benchmarks (where 24 MP encoding drops to 1.72–1.92× native), see [docs/benchmark-wazy.md](benchmark-wazy.md).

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
One warm-up encode each, then 3 interleaved wasm/native pairs with
alternating order; the gate compares the minimum wasm time with the
minimum native time, and every sample is logged. Both outputs are
byte-identical (915,223 bytes,
SHA-256 `56cfd717bee63d741276b23395cfabf7b90a2dd1c92566b806530ab16bb8afd1`),
so the timings are comparable. Machine: linux/arm64, 8 vCPUs, an
Android device under Termux/proot (DVFS and big.LITTLE scheduling
add ±30% sample noise). Screen state was not recorded. The native comparator was built
`-DWITH_SIMD=OFF` to match the wasm recipe; a stock SIMD native build
would likely be faster, so this choice is conservative (it, if
anything, understates the ratio).

Shared-machine runs (blocked sampling — all wasm, then all native —
while other sessions ran Chromium/Playwright workloads; absolute
times inflated roughly 1.6×, superseded by the quiet runs below):

| Run | wasm (min of 3) | native 4.1.1 (min of 3) | Ratio |
| --- | --- | --- | --- |
| shared 1 | 16.66 s | 4.80 s | 3.47× |
| shared 2 | 19.51 s | 4.86 s | 4.01× |

Quiet interleaved runs (other sessions idle), all samples:

| Run | Pair ratios (wasm/native) | wasm min | native min | Ratio of mins |
| --- | --- | --- | --- | --- |
| quiet 1 | 2.71×, 4.24×\*, 2.62× | 10.08 s | 2.81 s\* | **3.58× (fail)** |
| quiet 2 | 3.20×, 3.32×, 2.94× | 10.52 s | 3.58 s | **2.94× (pass)** |

\* Quiet 1 pair 2 has an outlier native sample (2.81 s vs ~3.85 s in
its sibling pairs) that sets the native minimum.

## Verdict: borderline ≈3× — maintainer decision needed (#9)

On a quiet machine the ratio straddles the gate: the two quiet runs
disagree under the test's ratio-of-mins criterion (3.58× fail driven
by the outlier, 2.94× pass), and the median of all six pair ratios
is ≈3.1×. Absolute times are ~10–12 s (wasm) vs ~3.6–3.9 s (native
typical). This is neither a trustworthy pass nor a trustworthy
fail — the honest summary is "≈3×, at the gate, on this arm64
device". Per ADR 0001 ("we revisit this if a 24 MP encode in
milestone 2 takes more than 3× as long"), #9 tracked the decision.

**Maintainer acceptance (2026-12-14):** accepted as-is. The Galaxy
A16 is a particularly weak device, so these figures are treated as
the floor case; absolute times on more competent hardware are
expected to be far lower (the x86_64 ratio remains unmeasured, and
a stock SIMD native build would likely widen it). #9 closed as
accepted; the options below remain on record:

- Amend ADR 0001 to accept ≈3× on arm64, with an x86_64 measurement
  for comparison.
- Repeat the measurement on x86_64 — the wazero compiler backend
  differs per architecture, so this result may not transfer.
- Revisit encoder settings only as a product decision: any change
  (e.g. `-fastcrush`) changes output bytes and would need its own
  ticket; the gate must not be passed by quietly weakening settings
  in one path only.

The test is opt-in (`MOZJPEG_BENCHMARK_24MP=1`) because it needs a
native MozJPEG 4.1.1 binary and takes ~1 minute; `go test ./...`
skips it.

On GitHub Actions, dispatch the `Benchmark 24MP` workflow
(`.github/workflows/benchmark.yml`): it builds the same native
comparator (pinned tarball SHA-256, `WITH_SIMD=OFF`) on an x86_64
runner and runs this test. The run is informational only, because
hosted-runner noise makes the ratio unsuitable as a gate; the log
is published in the run summary and as an artifact.

### GitHub Actions x86_64 run (2026-12-14)

Dispatched run
[49414294335](https://github.com/charlesroper/mozjpeg-cli/actions/runs/49414294335)
on a hosted `ubuntu-latest` runner (test log: linux/amd64, 2 CPUs).
Shared hosted machine: load was not controlled, co-tenant load is
unknown, and the runner is headless (no screen), so this is an
informational data point, not a gate verdict. Settings match the
method above: synthetic 6000×4000 PPM at `-quality 85`, native
cjpeg 4.1.1 built `WITH_SIMD=OFF` with pinned CMake 3.31.9. Outputs
were byte-identical to the arm64 runs (915,223 bytes, SHA-256
`56cfd717bee63d741276b23395cfabf7b90a2dd1c92566b806530ab16bb8afd1`),
so the timings are comparable.

| Sample | wasm | native | Pair ratio |
| --- | --- | --- | --- |
| 1 | 3.376 s | 1.110 s | 3.04× |
| 2 | 3.446 s | 1.211 s | 2.84× |
| 3 | 3.529 s | 1.099 s | 3.21× |

Minimums: wasm 3.376 s, native 1.099 s; ratio of mins **3.07×**
(the test's fail condition), median pair ratio 3.04×. The run
straddles the 3× gate on hosted x86_64 hardware, consistent with
the arm64 quiet runs above. It does not change the maintainer
acceptance recorded there.
