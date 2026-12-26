# Dual-architecture optimisation benchmarks (`wazy v0.10.0` vs `wazero v1.10.1`)

Recorded 26 December 2026 from `.github/workflows/benchmark.yml` and `benchmark_test.go`.

## Summary

Combining `wazy v0.10.0` + persistent disk compilation caching (`<os.UserCacheDir()>/mozjpeg/wasm-cache`) + bit-exact Go `flattenToPNM` fast paths cuts overall wall time by **62.9%** on `amd64` and **66.4%** on `arm64`, cuts peak RSS by **~49%** and brings 24 MP encoding well inside [ADR 0001](adr/0001-embedded-wasm-via-wazero.md)'s 3× native gate (**1.92×** on `amd64`, **1.72×** on `arm64`) with **0.00% output drift** across every workload.

## Test environment and method

- **Final combined run:** [`51924927006`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51924927006) (`perf/wazy-optimisations` at `b4de0d2` vs `v0.2.0` at `6fceecb`, 6 interleaved rounds, alternating `baseline, candidate` / `candidate, baseline` order, plus native reference per round).
- **Runners and conditions:** Shared GitHub-hosted Linux runners (headless, no screen, co-tenant load uncontrolled; interleaved sampling controls for runner drift):
  - `amd64`: `ubuntu-24.04`, 4 vCPUs, `Intel(R) Xeon(R) 6973P-C`.
  - `arm64`: `ubuntu-24.04-arm`, 4 vCPUs (`arm64` CPU model not printed by Go).
- **Toolchain:** Go `1.27.5`, `CGO_ENABLED=0 go build -trimpath`, `benchstat -alpha 0.05` (`golang.org/x/perf/cmd/benchstat@331cfee220ce`).
- **Native comparator:** MozJPEG `v4.1.1` `cjpeg-static` and `jpegtran-static`, built from the pinned tarball (`66b1b8d6...`) with CMake `3.31.9` and `-DCMAKE_BUILD_TYPE=Release -DWITH_SIMD=OFF -DENABLE_SHARED=OFF -DPNG_SUPPORTED=OFF -DWITH_TURBOJPEG=OFF` (matching [docs/benchmark-24mp.md](benchmark-24mp.md)).
- **Binary sizes (`go build -trimpath`, unstripped):**
  - `amd64`: `9,079,870 B` (`v0.2.0`) → `12,282,970 B` (`+3.20 MB`).
  - `arm64`: `8,676,705 B` (`v0.2.0`) → `11,612,371 B` (`+2.94 MB`).
- **Workloads (`benchmark_test.go`, deterministic generated fixtures, `-q 85` defaults):**
  - `StartupEncodeCold` / `StartupEncodeWarm`: 256×256 synthetic RGBA PNG, empty vs pre-warmed `XDG_CACHE_HOME`.
  - `StartupTranCold` / `StartupTranWarm`: 256×256 baseline JPEG with `tran --progressive`, empty vs pre-warmed `XDG_CACHE_HOME`.
  - `EndToEndPNG3MP` / `EndToEndJPEG3MP`: 2000×1504 (3.01 MP) synthetic RGBA PNG and baseline JPEG through the full CLI (`prepareInput` + `flattenToPNM` + `cjpeg.wasm`).
  - `Encode24MPPPM`: 6000×4000 (24 MP) binary PPM pass-through (`mozjpeg -q 85`, compared against native `cjpeg -quality 85 -progressive -sample 2x2`).
  - `TranProgressive3MP` / `TranRotate90_3MP`: 2000×1504 (3.01 MP) JPEG through `mozjpeg tran --progressive` and `mozjpeg tran --rotate 90` (compared against native `jpegtran -copy all`).

### Output invariance (0.00% SHA-256 drift)

Every workload produced identical SHA-256 digests across `v0.2.0` (`wazero`), candidate (`wazy` + disk cache + `flattenToPNM`), `amd64`, `arm64` and native MozJPEG 4.1.1:

| Workload | Output bytes | SHA-256 |
| --- | ---: | --- |
| `StartupEncode` | 18,158 | `2beb2419f3947b3e679c4926577510393917eecf426e23a72bfa44f68a95ae4a` |
| `StartupTran` | 26,212 | `187919551c6ec2aec20c6d7eec0ecb2ca39ad284e17dfb18be6e06a7c9027ba5` |
| `EndToEndPNG3MP` | 742,416 | `045df65499f76ba2249e390238257bfdb4167ebfd36f56fd787c489d20b3736b` |
| `EndToEndJPEG3MP` | 766,121 | `e5681be150dcc6b19e27bde6fa305a88f2feb4d17e309a228065d27b630f8cbb` |
| `Encode24MPPPM` | 404,510 | `d5c87cd455345109bc668ea698fd5b97a1241ab33ba15b925900fac7976ebf04` |
| `TranProgressive3MP` | 1,104,558 | `ce8db4efe99c2b59b70cc17bdecd0330a6f9ff87d2cd6d120d3916bbfd1cfb83` |
| `TranRotate90_3MP` | 1,099,920 | `12ff692785f5f20dac46aaa8acfc7bd515dc8feb6b21e83b1c57fe9c47bf36d2` |

## Final combined results (`51924927006`, `n = 6`, all `p = 0.002`)

### Wall time (medians, `benchstat`)

| Workload | `amd64` `v0.2.0` → cand | `amd64` vs `v0.2.0` | `arm64` `v0.2.0` → cand | `arm64` vs `v0.2.0` | vs native (`amd64` / `arm64`) |
| --- | ---: | ---: | ---: | ---: | ---: |
| `StartupEncodeCold` | 199.1 ms → 56.6 ms | **-71.58%** | 213.3 ms → 55.4 ms | **-74.02%** | — |
| `StartupEncodeWarm` | 186.5 ms → 27.5 ms | **-85.23%** | 212.8 ms → 27.7 ms | **-86.97%** | — |
| `StartupTranCold` | 137.7 ms → 45.7 ms | **-66.79%** | 154.1 ms → 43.4 ms | **-71.86%** | — |
| `StartupTranWarm` | 138.1 ms → 22.5 ms | **-83.71%** | 153.2 ms → 21.9 ms | **-85.71%** | — |
| `EndToEndPNG3MP` | 1,402.2 ms → 799.8 ms | **-42.96%** | 1,588.4 ms → 780.0 ms | **-50.89%** | — |
| `EndToEndJPEG3MP` | 1,514.3 ms → 841.9 ms | **-44.41%** | 1,694.6 ms → 837.6 ms | **-50.57%** | — |
| `Encode24MPPPM` | 3.172 s → 1.767 s | **-44.28%** | 3.602 s → 1.844 s | **-48.81%** | **1.92×** / **1.72×** |
| `TranProgressive3MP` | 959.8 ms → 550.5 ms | **-42.65%** | 954.8 ms → 541.3 ms | **-43.31%** | **1.43×** / **1.49×** |
| `TranRotate90_3MP` | 1,046.4 ms → 604.7 ms | **-42.21%** | 1,038.1 ms → 591.6 ms | **-43.01%** | **1.41×** / **1.48×** |
| **Geomean** | **552.2 ms → 204.8 ms** | **-62.91%** | **601.4 ms → 202.1 ms** | **-66.39%** | — |

### Peak RSS (medians, `benchstat`)

| Workload | `amd64` `v0.2.0` → cand | `amd64` delta | `arm64` `v0.2.0` → cand | `arm64` delta |
| --- | ---: | ---: | ---: | ---: |
| `StartupEncodeCold` | 36.29 MiB → 26.61 MiB | **-26.69%** | 36.15 MiB → 24.50 MiB | **-32.23%** |
| `StartupEncodeWarm` | 37.20 MiB → 12.36 MiB | **-66.79%** | 35.30 MiB → 12.12 MiB | **-65.67%** |
| `StartupTranCold` | 33.28 MiB → 27.59 MiB | **-17.09%** | 32.74 MiB → 25.65 MiB | **-21.65%** |
| `StartupTranWarm` | 33.03 MiB → 11.22 MiB | **-66.03%** | 32.65 MiB → 10.86 MiB | **-66.73%** |
| `EndToEndPNG3MP` | 125.13 MiB → 62.57 MiB | **-50.00%** | 125.01 MiB → 62.18 MiB | **-50.26%** |
| `EndToEndJPEG3MP` | 122.54 MiB → 57.00 MiB | **-53.49%** | 122.27 MiB → 58.53 MiB | **-52.13%** |
| `Encode24MPPPM` | 487.3 MiB → 302.5 MiB | **-37.92%** | 486.7 MiB → 302.0 MiB | **-37.95%** |
| `TranProgressive3MP` | 104.59 MiB → 52.79 MiB | **-49.53%** | 102.07 MiB → 52.40 MiB | **-48.67%** |
| `TranRotate90_3MP` | 105.77 MiB → 50.22 MiB | **-52.52%** | 111.70 MiB → 49.93 MiB | **-55.30%** |
| **Geomean** | **79.20 MiB → 40.47 MiB** | **-48.91%** | **78.69 MiB → 39.57 MiB** | **-49.71%** |

## Sequenced lever experiments (isolated A/B runs)

Each lever was benchmarked in isolation before deciding whether to keep or drop it:

| Experiment | Run ID | Baseline | Key findings (`amd64` / `arm64`) | Verdict |
| --- | --- | --- | --- | --- |
| `wazy v0.10.0` + disk cache (default tiering) | [`51923389994`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51923389994) | `v0.2.0` (`wazero`) | Wall geomean `-62.1%` / `-65.1%`; warm startup `-84.5%` to `-85.9%`; 24 MP `-44.1%` / `-48.2%` (`1.91×` / `1.76×` native); RSS `-45.9%` (`arm64`). | **Keep** |
| `WithTiering(false)` | [`51923767529`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51923767529) | `wazy` + cache (`e97a516`) | Cold startup regressed `+133–155%` wall and `+174–180%` RSS; warm compute gained `<3.2%`. | **Drop** |
| C `-O3 -msimd128 -flto` rebuild of `.wasm` | [`51924300388`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51924300388) + [`51924305996`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51924305996) | `wazy` + cache (`e97a516`) | Shrank `.wasm` by 15–19% and sped up `amd64` 24 MP by `-10.0%`, but regressed cold startup `+102–197%` wall / `+217–266%` RSS (SIMD128 bypasses `wazy`'s one-pass compiler), regressed `TranRotate90_3MP`, gained `<2.1%` on `arm64` encodes and broke `x86_64` vs `arm64` LTO build hash parity. | **Drop** |
| Go `flattenToPNM` fast paths (`main.go`) | [`51923994679`](https://github.com/charlesroper/mozjpeg-cli/actions/runs/51923994679) | `wazy` + cache (`e97a516`) | `EndToEndPNG3MP` `-10.5%` / `-15.2%`; `EndToEndJPEG3MP` `-9.6%` / `-13.7%`; `StartupEncodeWarm` `-8.1%` / `-9.4%`; 3 MP RSS `-22%` to `-23%` (`arm64`); 0% output drift. | **Keep** |

## Per-sample wall times (`51924927006`, ms)

### `amd64` (`ubuntu-24.04`, Xeon 6973P-C)

| Workload | `v0.2.0` (`wazero`) samples (ms) | Candidate (`wazy` + cache + `flattenToPNM`) samples (ms) | Native 4.1.1 samples (ms) |
| --- | --- | --- | --- |
| `StartupEncodeCold` | 211.2, 185.6, 187.0, 188.3, 209.9, 217.4 | 60.3, 62.9, 64.4, 52.9, 52.8, 52.8 | — |
| `StartupEncodeWarm` | 187.9, 184.5, 185.8, 187.1, 185.7, 208.9 | 28.4, 27.4, 30.5, 27.5, 27.5, 27.2 | — |
| `StartupTranCold` | 140.1, 136.7, 136.7, 136.2, 138.7, 152.4 | 43.5, 43.1, 45.9, 45.6, 45.9, 47.0 | — |
| `StartupTranWarm` | 138.2, 137.4, 137.9, 137.9, 144.9, 147.0 | 30.5, 31.5, 23.5, 21.5, 21.0, 21.2 | — |
| `EndToEndPNG3MP` | 1401.7, 1398.0, 1395.9, 1512.1, 1402.6, 1449.5 | 799.7, 798.6, 837.8, 799.9, 795.1, 803.2 | — |
| `EndToEndJPEG3MP` | 1550.2, 1472.0, 1471.8, 1636.7, 1478.5, 1553.2 | 847.1, 866.6, 839.3, 839.9, 837.3, 843.8 | — |
| `Encode24MPPPM` | 3116.1, 3227.4, 3243.5, 3068.9, 3065.9, 3509.4 | 1758.1, 1720.7, 1796.4, 1776.8, 1778.8, 1732.1 | 912.7, 916.9, 916.4, 919.9, 919.8, 1021.8 |
| `TranProgressive3MP` | 990.8, 944.3, 958.1, 961.5, 941.7, 1075.4 | 549.3, 551.4, 552.3, 549.2, 549.6, 554.6 | 435.5, 383.3, 382.2, 384.0, 383.6, 435.9 |
| `TranRotate90_3MP` | 1035.8, 1047.9, 1059.6, 1044.9, 1044.3, 1198.2 | 637.7, 604.8, 603.5, 604.6, 602.8, 613.5 | 430.0, 427.1, 428.6, 483.2, 428.2, 486.4 |

### `arm64` (`ubuntu-24.04-arm`)

| Workload | `v0.2.0` (`wazero`) samples (ms) | Candidate (`wazy` + cache + `flattenToPNM`) samples (ms) | Native 4.1.1 samples (ms) |
| --- | --- | --- | --- |
| `StartupEncodeCold` | 211.8, 214.5, 213.5, 213.1, 213.5, 211.3 | 53.0, 62.6, 54.4, 56.4, 50.2, 58.7 | — |
| `StartupEncodeWarm` | 211.8, 213.9, 211.2, 214.2, 212.1, 213.4 | 27.8, 27.2, 27.4, 27.7, 27.8, 27.8 | — |
| `StartupTranCold` | 154.1, 155.3, 154.7, 152.5, 154.1, 152.4 | 43.5, 45.7, 42.5, 43.3, 42.1, 45.1 | — |
| `StartupTranWarm` | 151.9, 154.6, 152.6, 153.9, 153.0, 153.3 | 21.5, 21.8, 21.9, 22.0, 21.9, 22.1 | — |
| `EndToEndPNG3MP` | 1588.1, 1583.6, 1589.0, 1610.4, 1588.0, 1588.7 | 780.9, 779.9, 779.4, 778.2, 780.1, 781.5 | — |
| `EndToEndJPEG3MP` | 1694.7, 1691.7, 1694.5, 1694.3, 1697.5, 1697.2 | 838.1, 838.0, 836.9, 837.2, 836.6, 840.4 | — |
| `Encode24MPPPM` | 3591.0, 3591.8, 3606.8, 3600.9, 3606.8, 3602.6 | 1844.7, 1841.4, 1858.0, 1842.5, 1830.6, 1867.3 | 1070.2, 1070.3, 1068.3, 1072.0, 1075.8, 1074.4 |
| `TranProgressive3MP` | 951.8, 953.7, 955.9, 957.7, 950.4, 957.3 | 539.5, 541.3, 541.2, 540.8, 541.5, 548.3 | 363.8, 363.4, 363.0, 364.1, 364.0, 362.4 |
| `TranRotate90_3MP` | 1038.3, 1036.4, 1037.3, 1045.0, 1041.5, 1037.8 | 590.2, 592.9, 591.7, 591.6, 591.4, 591.6 | 400.3, 401.0, 401.4, 400.5, 401.1, 398.6 |

## Per-sample peak RSS (`51924927006`, MiB)

### `amd64` (`ubuntu-24.04`, Xeon 6973P-C)

| Workload | `v0.2.0` (`wazero`) samples (MiB) | Candidate (`wazy` + cache + `flattenToPNM`) samples (MiB) | Native 4.1.1 samples (MiB) |
| --- | --- | --- | --- |
| `StartupEncodeCold` | 36.6, 36.6, 34.4, 36.6, 36.0, 35.6 | 27.3, 26.4, 26.5, 26.4, 26.9, 26.7 | — |
| `StartupEncodeWarm` | 37.1, 36.5, 35.7, 37.6, 37.4, 37.3 | 12.4, 12.3, 12.6, 12.3, 12.4, 12.5 | — |
| `StartupTranCold` | 33.3, 32.8, 33.3, 33.5, 32.7, 33.2 | 29.1, 27.7, 26.7, 28.9, 26.6, 27.5 | — |
| `StartupTranWarm` | 32.5, 32.3, 33.0, 33.1, 33.6, 33.7 | 11.3, 11.2, 11.2, 11.2, 11.2, 11.2 | — |
| `EndToEndPNG3MP` | 125.8, 124.9, 125.2, 125.0, 124.5, 125.2 | 62.5, 62.5, 62.2, 62.7, 62.6, 62.8 | — |
| `EndToEndJPEG3MP` | 122.4, 123.0, 122.7, 122.4, 122.4, 122.7 | 57.0, 56.5, 57.1, 57.3, 57.0, 56.7 | — |
| `Encode24MPPPM` | 487.6, 487.2, 487.4, 487.4, 487.2, 487.1 | 302.5, 302.5, 302.3, 302.5, 302.6, 302.5 | 141.5, 141.5, 141.3, 141.5, 141.5, 141.3 |
| `TranProgressive3MP` | 105.1, 98.0, 88.1, 104.1, 115.8, 111.7 | 52.7, 52.8, 52.8, 52.9, 52.6, 53.3 | 18.2, 18.2, 18.1, 18.1, 18.0, 18.2 |
| `TranRotate90_3MP` | 106.2, 105.1, 105.3, 108.0, 87.7, 118.3 | 50.2, 49.8, 50.5, 50.3, 50.3, 50.1 | 27.3, 27.2, 27.2, 27.2, 27.2, 27.2 |

### `arm64` (`ubuntu-24.04-arm`)

| Workload | `v0.2.0` (`wazero`) samples (MiB) | Candidate (`wazy` + cache + `flattenToPNM`) samples (MiB) | Native 4.1.1 samples (MiB) |
| --- | --- | --- | --- |
| `StartupEncodeCold` | 35.1, 36.5, 36.5, 35.8, 35.4, 36.6 | 24.4, 25.7, 25.1, 24.4, 24.6, 24.4 | — |
| `StartupEncodeWarm` | 36.6, 35.3, 35.1, 35.5, 33.3, 35.3 | 12.4, 12.1, 12.1, 11.9, 12.1, 11.7 | — |
| `StartupTranCold` | 32.8, 32.6, 33.0, 32.8, 32.7, 32.5 | 26.2, 25.6, 25.1, 26.6, 25.1, 25.7 | — |
| `StartupTranWarm` | 32.7, 31.7, 33.2, 32.7, 32.6, 32.5 | 10.7, 10.9, 10.9, 10.9, 11.1, 10.9 | — |
| `EndToEndPNG3MP` | 125.2, 124.7, 115.3, 125.3, 125.0, 125.0 | 62.0, 62.1, 62.2, 62.2, 62.1, 62.2 | — |
| `EndToEndJPEG3MP` | 122.5, 122.2, 122.2, 122.3, 122.5, 122.0 | 58.6, 58.2, 58.5, 58.2, 58.6, 58.9 | — |
| `Encode24MPPPM` | 486.6, 486.3, 486.4, 486.9, 486.8, 486.8 | 302.2, 302.4, 302.1, 301.9, 301.7, 301.9 | 140.8, 140.7, 140.8, 140.8, 140.8, 140.8 |
| `TranProgressive3MP` | 114.8, 104.4, 106.0, 92.2, 87.7, 99.8 | 52.6, 52.1, 52.4, 52.6, 52.4, 52.4 | 17.8, 17.8, 17.8, 17.8, 17.8, 17.7 |
| `TranRotate90_3MP` | 107.9, 115.6, 107.5, 115.5, 115.5, 104.8 | 49.9, 49.9, 49.9, 49.6, 50.1, 50.1 | 26.8, 26.8, 26.8, 26.8, 26.9, 26.8 |

## Per-sample data for isolated lever runs

All isolated runs used the same GitHub-hosted headless Linux runners (`ubuntu-24.04` `amd64` and `ubuntu-24.04-arm` `arm64`, 4 vCPUs, 6 interleaved rounds, identical fixtures and `-q 85` defaults):

| Run / lever | Arch | Workload (metric) | Baseline samples | Candidate samples |
| --- | --- | --- | --- | --- |
| `51923389994` (`wazy` + cache vs `v0.2.0`) | `amd64` | `StartupEncodeWarm` (ms) | 195.1, 192.7, 191.2, 192.6, 193.3, 193.1 | 30.3, 30.2, 29.8, 30.0, 29.4, 29.9 |
| `51923389994` (`wazy` + cache vs `v0.2.0`) | `amd64` | `Encode24MPPPM` (ms) | 3348.1, 3255.9, 3246.9, 3271.4, 3246.6, 3335.1 | 1841.8, 1832.6, 1816.9, 1839.0, 1811.8, 1806.7 |
| `51923389994` (`wazy` + cache vs `v0.2.0`) | `arm64` | `StartupEncodeWarm` (ms) | 210.5, 211.1, 211.9, 209.7, 211.7, 207.2 | 30.3, 30.8, 30.3, 30.6, 29.6, 29.1 |
| `51923389994` (`wazy` + cache vs `v0.2.0`) | `arm64` | `Encode24MPPPM` (ms) | 3598.7, 3601.6, 3610.2, 3606.3, 3601.4, 3607.2 | 1867.7, 1875.8, 1864.8, 1862.9, 1868.5, 1872.6 |
| `51923767529` (`WithTiering(false)` vs `e97a516`) | `amd64` | `StartupEncodeCold` (ms) | 49.9, 47.9, 50.6, 46.1, 49.7, 49.5 | 115.0, 111.4, 116.7, 118.6, 119.3, 113.7 |
| `51923767529` (`WithTiering(false)` vs `e97a516`) | `amd64` | `StartupEncodeCold` (MiB) | 26.1, 26.5, 25.8, 26.7, 26.9, 26.8 | 67.1, 69.0, 71.0, 70.1, 71.7, 68.2 |
| `51923767529` (`WithTiering(false)` vs `e97a516`) | `arm64` | `StartupEncodeCold` (ms) | 52.5, 52.6, 50.6, 50.7, 50.7, 51.8 | 112.0, 114.9, 114.7, 114.7, 112.0, 120.9 |
| `51923767529` (`WithTiering(false)` vs `e97a516`) | `arm64` | `StartupEncodeCold` (MiB) | 24.6, 24.7, 24.2, 25.7, 25.4, 25.1 | 66.4, 69.6, 72.2, 70.6, 65.6, 69.7 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `amd64` | `EndToEndPNG3MP` (ms) | 1193.5, 1191.4, 1195.9, 1202.4, 1192.4, 1183.3 | 1065.8, 1068.3, 1069.8, 1108.7, 1067.7, 1058.2 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `amd64` | `EndToEndJPEG3MP` (ms) | 1259.8, 1252.6, 1253.0, 1256.6, 1250.4, 1246.1 | 1133.0, 1130.1, 1131.6, 1142.3, 1133.9, 1118.9 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `arm64` | `EndToEndPNG3MP` (ms) | 765.3, 745.9, 747.6, 749.9, 742.1, 738.1 | 631.5, 631.7, 633.3, 633.4, 634.6, 633.9 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `arm64` | `EndToEndPNG3MP` (MiB) | 88.9, 84.0, 90.0, 75.2, 76.0, 75.6 | 62.0, 62.1, 62.4, 62.3, 62.2, 62.4 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `arm64` | `EndToEndJPEG3MP` (ms) | 779.1, 778.8, 781.3, 782.1, 775.8, 779.4 | 671.8, 672.5, 674.4, 675.1, 673.1, 672.2 |
| `51923994679` (`flattenToPNM` vs `e97a516`) | `arm64` | `EndToEndJPEG3MP` (MiB) | 73.2, 73.5, 73.7, 72.1, 73.6, 72.1 | 56.4, 56.9, 56.2, 56.2, 56.5, 56.7 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `amd64` | `StartupEncodeCold` (ms) | 54.0, 46.2, 46.2, 49.0, 44.8, 44.9 | 156.0, 103.7, 99.0, 119.0, 103.0, 104.4 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `amd64` | `Encode24MPPPM` (ms) | 1426.0, 1440.1, 1405.9, 1375.0, 1351.9, 1373.6 | 1254.4, 1292.5, 1286.5, 1247.8, 1228.6, 1238.6 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `amd64` | `TranRotate90_3MP` (ms) | 498.6, 491.7, 495.3, 495.4, 508.4, 496.0 | 511.6, 505.2, 523.6, 507.8, 500.9, 497.2 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `arm64` | `StartupEncodeCold` (ms) | 56.0, 59.0, 57.3, 54.8, 63.0, 59.9 | 107.1, 116.9, 118.5, 117.7, 111.1, 118.8 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `arm64` | `StartupEncodeCold` (MiB) | 25.1, 25.2, 25.4, 25.1, 25.2, 24.9 | 79.7, 78.6, 84.8, 80.1, 82.1, 77.0 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `arm64` | `Encode24MPPPM` (ms) | 1878.3, 1860.4, 1868.8, 1862.5, 1866.0, 1886.8 | 1828.0, 1824.7, 1827.2, 1829.2, 1837.7, 1843.0 |
| `51924300388` (C SIMD128+LTO vs `e97a516`) | `arm64` | `TranRotate90_3MP` (MiB) | 49.7, 49.7, 49.8, 49.8, 49.7, 49.8 | 72.1, 72.4, 72.1, 72.2, 72.1, 71.9 |
