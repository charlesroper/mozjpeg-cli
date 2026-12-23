# Add a `tran` subcommand for lossless JPEG transforms

Issue #1 deferred a `jpegtran` lossless mode to v0.2.0 while v0.1.0 shipped encoding only. We add it as a `tran` subcommand embedding a second wasm module (`jpegtran.wasm`) from the same pinned build workflow, rather than as a root-command flag, because encoding (decode and re-compress PNG/JPEG/PPM inputs) and transforming (finished JPEGs only, disjoint flags) would otherwise form one flag set full of invalid combinations. Within `tran`, a rotate or flip resets a non-1 EXIF orientation tag to 1 — jpegtran copies the stale tag unchanged, which makes EXIF-aware viewers apply it a second time — and crop is restricted to block-aligned rectangles so "lossless" holds exactly.

## Considered Options

- **Root `--lossless` flag**: smaller CLI diff, but quality/sampling flags and rotate/flip/crop flags would coexist on one command with a validation matrix of meaningless combinations.
- **Faithful orientation copy (upstream jpegtran)**: simplest, but a rotated phone photo displays double-rotated in EXIF-aware viewers.
- **Display-preserving orientation rewrite**: adjusts the tag by composing the old orientation with the requested transform so viewers see the turn applied to the displayed image; rejected as host-side rewrite machinery across all 8 orientation values for a semantics jpegtran users do not expect.
- **Imperfect crop**: allows arbitrary rectangles by re-encoding partial edge blocks; rejected because it silently breaks the lossless promise.
