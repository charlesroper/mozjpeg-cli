#!/usr/bin/env bash
# Rebuild a stripped wasm module (cjpeg.wasm by default, or jpegtran.wasm
# with the jpegtran-static target) from pinned sources. Recipe reused from
# picrunch's .github/workflows/wasi.yml (mozjpeg job); see README.md.
# Usage: build.sh <work-dir> <output-wasm> [target] (Linux hosts only: the
# pinned wasi-sdk and CMake archives are the linux builds)
set -euo pipefail
if [[ "$(uname -s)" != Linux ]]; then
  echo "build.sh supports Linux hosts only (got $(uname -s))" >&2
  exit 1
fi

MOZJPEG_VERSION="v4.1.1"
MOZJPEG_SHA256="66b1b8d6b55d263f35f27f55acaaa3234df2a401232de99b6d099e2bb0a9d196"
WASI_SDK_RELEASE="wasi-sdk-35"
WASI_SDK_VERSION="35.0"
CMAKE_VERSION="3.31.9"
case "$(uname -m)" in
x86_64 | amd64)
  WASI_SDK_ARCH="x86_64"
  CMAKE_ARCH="x86_64"
  WASI_SDK_SHA256="92848e3c1e3ba924d88489232ab916af7e7ff143ae9dd5f0e437ee0ba4e88d72"
  CMAKE_SHA256="312d78e0b7c5c9b4a97a87a46c3e525aa84895fe8135c238c4616bba73dc9518"
  ;;
aarch64 | arm64)
  WASI_SDK_ARCH="arm64"
  CMAKE_ARCH="aarch64"
  # Arm64 pins: wasi-sdk asset digest (gh api) and cmake.org SHA-256.txt.
  WASI_SDK_SHA256="9f80f1cf1a9fcbcd205a9ac1f0a73b3e979b1f21a91838969429a4fd6401c76d"
  CMAKE_SHA256="09b7127b09e3d3ed5fa894f4e59f6a01112f267da6acc4249e46dba97b14afcb"
  ;;
*)
  echo "unsupported host architecture: $(uname -m)" >&2
  exit 1
  ;;
esac
# Fixed so any __DATE__/__TIME__ expansions cannot drift between rebuilds.
export SOURCE_DATE_EPOCH="1660521600"

work="${1:?usage: build.sh <work-dir> <output-wasm> [target]}"
out="${2:?usage: build.sh <work-dir> <output-wasm> [target]}"
target="${3:-cjpeg-static}"
case "$work" in /*) ;; *) work="$PWD/$work" ;; esac
case "$out" in /*) ;; *) out="$PWD/$out" ;; esac
mkdir -p "$work" "$(dirname "$out")"

# Rebuild from scratch: drop anything a previous run left in the work dir.
rm -rf "$work/build" "$work/wasi-sdk.tar.gz" "$work/cmake.tar.gz" "$work/mozjpeg.tar.gz" \
  "$work/wasi-sdk-${WASI_SDK_VERSION}-${WASI_SDK_ARCH}-linux" \
  "$work/cmake-${CMAKE_VERSION}-linux-${CMAKE_ARCH}" \
  "$work/mozjpeg-${MOZJPEG_VERSION#v}"

fetch() { # fetch <file> <url> <sha256>
  curl -fsSL -o "$work/$1" "$2"
  echo "$3  $work/$1" | sha256sum -c -
}
fetch wasi-sdk.tar.gz \
  "https://github.com/WebAssembly/wasi-sdk/releases/download/${WASI_SDK_RELEASE}/wasi-sdk-${WASI_SDK_VERSION}-${WASI_SDK_ARCH}-linux.tar.gz" \
  "$WASI_SDK_SHA256"
fetch cmake.tar.gz \
  "https://cmake.org/files/v${CMAKE_VERSION%.*}/cmake-${CMAKE_VERSION}-linux-${CMAKE_ARCH}.tar.gz" \
  "$CMAKE_SHA256"
fetch mozjpeg.tar.gz \
  "https://github.com/mozilla/mozjpeg/archive/refs/tags/${MOZJPEG_VERSION}.tar.gz" \
  "$MOZJPEG_SHA256"
tar -xzf "$work/wasi-sdk.tar.gz" -C "$work"
tar -xzf "$work/cmake.tar.gz" -C "$work"
tar -xzf "$work/mozjpeg.tar.gz" -C "$work"

sdk="$work/wasi-sdk-${WASI_SDK_VERSION}-${WASI_SDK_ARCH}-linux"
cmake="$work/cmake-${CMAKE_VERSION}-linux-${CMAKE_ARCH}/bin/cmake"
# Single-threaded WASI Preview 1 only (wazero has no threads): no SIMD, no
# shared libs, no PNG input (the Go wrapper feeds PPM), no TurboJPEG API.
"$cmake" -S "$work/mozjpeg-${MOZJPEG_VERSION#v}" -B "$work/build" \
  -DCMAKE_TOOLCHAIN_FILE="$sdk/share/cmake/wasi-sdk-p1.cmake" \
  -DCMAKE_BUILD_TYPE=Release -DBUILD=wasm \
  -DWITH_SIMD=OFF -DENABLE_SHARED=OFF -DPNG_SUPPORTED=OFF -DWITH_TURBOJPEG=OFF
"$cmake" --build "$work/build" --target "$target"
cp "$work/build/$target" "$out"
# Strip DWARF/name sections: smaller, and removes build-path bytes so the
# hash does not depend on the build directory.
"$sdk/bin/llvm-strip" "$out"
chmod 0644 "$out"
sha256sum "$out"
