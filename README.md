# mozjpeg-cli

A portable MozJPEG encoder in a single Go executable. The MozJPEG encoder runs as WebAssembly inside the Go process, so the same encoder works on Linux, macOS and Windows without cgo or a separate runtime.

This is an unofficial project. It is not affiliated with Mozilla or the upstream MozJPEG project.

## Status

Planning only. No code, build or release exists yet.

The implementation plan is in [PLAN.md](PLAN.md). Charles will review the plan with a more powerful frontier model before any build starts. The plan records that review gate and must not be bypassed.

## Working name

Repository: `mozjpeg-cli`. Binary: `mozjpeg`.

The name is provisional until the plan review is complete.
