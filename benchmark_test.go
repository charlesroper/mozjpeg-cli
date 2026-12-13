package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charlesroper/mozjpeg-cli/internal/wasm"
)

// Test24MPBenchmarkGate encodes a 24 MP image with the embedded
// cjpeg.wasm and with a native MozJPEG 4.1.1 cjpeg on this machine,
// using identical settings, and fails if the wasm encode takes more
// than 3x the native one (ADR 0001). It is opt-in because it needs a
// native MozJPEG 4.1.1 binary and takes seconds:
//
//	MOZJPEG_BENCHMARK_24MP=1 MOZJPEG_NATIVE_CJPEG=/path/to/cjpeg-static go test -run Test24MPBenchmarkGate -v .
//
// Results are recorded in docs/benchmark-24mp.md.
func Test24MPBenchmarkGate(t *testing.T) {
	if os.Getenv("MOZJPEG_BENCHMARK_24MP") == "" {
		t.Skip("set MOZJPEG_BENCHMARK_24MP=1 to run the 24 MP benchmark gate (ADR 0001)")
	}
	native, explicit := os.Getenv("MOZJPEG_NATIVE_CJPEG"), false
	if native != "" {
		explicit = true
	} else {
		found, err := exec.LookPath("cjpeg")
		if err != nil {
			t.Skip("no native cjpeg on PATH; set MOZJPEG_NATIVE_CJPEG")
		}
		native = found
	}
	versionOut, _ := exec.Command(native, "-version").CombinedOutput()
	if !strings.Contains(string(versionOut), "mozjpeg version 4.1.1") {
		msg := fmt.Sprintf("native cjpeg %q is not MozJPEG 4.1.1: %s", native, strings.TrimSpace(string(versionOut)))
		if explicit {
			t.Fatalf("%s (the ADR 0001 gate requires native cjpeg 4.1.1)", msg)
		}
		t.Skip(msg)
	}

	const w, h = 6000, 4000 // 24 MP
	ppm := makePPM24MP(w, h)
	args := []string{"-quality", "85"} // progressive is the MozJPEG default in both

	runNative := func() ([]byte, error) {
		cmd := exec.Command(native, args...)
		cmd.Stdin = bytes.NewReader(ppm)
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(errBuf.String()))
		}
		return out.Bytes(), nil
	}
	runWasm := func() ([]byte, error) {
		return wasm.Encode(bytes.NewReader(ppm), args...)
	}

	// Warm-up absorbs wasm compilation/JIT and page-cache effects.
	if _, err := runWasm(); err != nil {
		t.Fatalf("wasm warm-up encode: %v", err)
	}
	if _, err := runNative(); err != nil {
		t.Fatalf("native warm-up encode: %v", err)
	}

	// Interleave wasm/native pairs (alternating order) so machine
	// load or thermal drift hits both sides in the same time window
	// instead of biasing one blocked run.
	const runs = 3
	var wasmSamples, nativeSamples []time.Duration
	var wasmOut, nativeOut []byte
	timeOne := func(name string, fn func() ([]byte, error)) ([]byte, time.Duration) {
		start := time.Now()
		out, err := fn()
		d := time.Since(start)
		if err != nil {
			t.Fatalf("%s encode: %v", name, err)
		}
		return out, d
	}
	for i := 0; i < runs; i++ {
		var wasmDur, nativeDur time.Duration
		if i%2 == 0 {
			wasmOut, wasmDur = timeOne("wasm", runWasm)
			nativeOut, nativeDur = timeOne("native", runNative)
		} else {
			nativeOut, nativeDur = timeOne("native", runNative)
			wasmOut, wasmDur = timeOne("wasm", runWasm)
		}
		wasmSamples = append(wasmSamples, wasmDur)
		nativeSamples = append(nativeSamples, nativeDur)
		t.Logf("sample %d: wasm %v, native %v (pair ratio %.2fx)", i+1, wasmDur, nativeDur, float64(wasmDur)/float64(nativeDur))
	}
	wasmMin, nativeMin := minOf(wasmSamples), minOf(nativeSamples)

	// Outputs must match for the timings to be comparable.
	wasmHash := sha256.Sum256(wasmOut)
	nativeHash := sha256.Sum256(nativeOut)
	if wasmHash != nativeHash {
		t.Fatalf("wasm and native outputs differ (wasm %d bytes sha256 %x, native %d bytes sha256 %x); timings are not comparable",
			len(wasmOut), wasmHash, len(nativeOut), nativeHash)
	}

	ratio := float64(wasmMin) / float64(nativeMin)
	t.Logf("24 MP benchmark (%dx%d, -quality 85, %s/%s, %d CPUs):", w, h, runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	t.Logf("wasm   (embedded cjpeg.wasm): %v (min of %d), %d bytes, sha256 %x", wasmMin, runs, len(wasmOut), wasmHash)
	t.Logf("native (%s, %s): %v (min of %d)", native, strings.TrimSpace(string(versionOut)), nativeMin, runs)
	t.Logf("ratio wasm/native: %.2fx (gate: <= 3.00x, ADR 0001)", ratio)
	if ratio > 3.0 {
		t.Fatalf("wasm encode is %.2fx native (%v vs %v), exceeding the ADR 0001 gate of 3x; escalate before shipping", ratio, wasmMin, nativeMin)
	}
}

func minOf(ds []time.Duration) time.Duration {
	best := ds[0]
	for _, d := range ds[1:] {
		if d < best {
			best = d
		}
	}
	return best
}

func makePPM24MP(w, h int) []byte {
	var b bytes.Buffer
	b.Grow(15 + w*h*3)
	fmt.Fprintf(&b, "P6\n%d %d\n255\n", w, h)
	pix := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			pix[i] = byte(x * 255 / w)
			pix[i+1] = byte(y * 255 / h)
			pix[i+2] = byte((x ^ y) & 0xff)
		}
	}
	b.Write(pix)
	return b.Bytes()
}
