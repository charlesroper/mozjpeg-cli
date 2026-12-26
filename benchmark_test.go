package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

// Multi-workload subprocess benchmarks for before/after A/B comparison.
//
// Environment variables:
//   MOZJPEG_BENCH_BIN           prebuilt mozjpeg binary (default: builds .)
//   MOZJPEG_BENCH_CACHE_DIR     persistent XDG_CACHE_HOME for warm runs
//   MOZJPEG_BENCH_FIXTURE_DIR   shared directory for generated fixtures
//   MOZJPEG_BENCH_HASHES_FILE   JSON map of benchmark key -> expected SHA-256
//   MOZJPEG_BENCH_HASHES_MODE   "record" or "verify" (requires HASHES_FILE)
//   MOZJPEG_NATIVE_CJPEG        native MozJPEG 4.1.1 cjpeg path
//   MOZJPEG_NATIVE_JPEGTRAN     native MozJPEG 4.1.1 jpegtran path

const (
	benchEnvBin         = "MOZJPEG_BENCH_BIN"
	benchEnvCacheDir    = "MOZJPEG_BENCH_CACHE_DIR"
	benchEnvFixtureDir  = "MOZJPEG_BENCH_FIXTURE_DIR"
	benchEnvHashesFile  = "MOZJPEG_BENCH_HASHES_FILE"
	benchEnvHashesMode  = "MOZJPEG_BENCH_HASHES_MODE"
	benchEnvNativeCjpeg = "MOZJPEG_NATIVE_CJPEG"
	benchEnvNativeTran  = "MOZJPEG_NATIVE_JPEGTRAN"
)

var (
	benchBinOnce sync.Once
	benchBinPath string
	benchBinErr  error

	benchFixOnce sync.Once
	benchFixDir  string
	benchFixErr  error

	benchHashMu sync.Mutex
)

func getBenchBinary(tb testing.TB) string {
	tb.Helper()
	if p := os.Getenv(benchEnvBin); p != "" {
		return p
	}
	benchBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mozjpeg-bench-bin-*")
		if err != nil {
			benchBinErr = err
			return
		}
		name := "mozjpeg"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", bin, ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			benchBinErr = fmt.Errorf("go build mozjpeg: %v\n%s", err, out)
			return
		}
		benchBinPath = bin
	})
	if benchBinErr != nil {
		tb.Fatal(benchBinErr)
	}
	return benchBinPath
}

type benchFixtures struct {
	smallPNG    string
	smallJPG    string
	photo3MPPNG string
	photo3MPJPG string
	ppm24MP     string
}

func makeSyntheticNRGBA(w, h int, withAlpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			// Smooth gradient plus deterministic high-frequency detail so
			// encoders perform realistic DCT, quantisation and Huffman work.
			hval := uint32(x*73856093^y*19349663) >> 24
			r := uint8((x*255/w + int(hval&0x1f)) & 0xff)
			g := uint8((y*255/h + int((hval>>3)&0x1f)) & 0xff)
			b := uint8(((x^y)&0xff + int((hval>>5)&0x0f)) & 0xff)
			a := uint8(255)
			if withAlpha && (x+y)%17 == 0 {
				a = uint8(128 + (x & 0x7f))
			}
			off := x * 4
			row[off+0] = r
			row[off+1] = g
			row[off+2] = b
			row[off+3] = a
		}
	}
	return img
}

func writeFileIfMissing(path string, gen func() ([]byte, error)) error {
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return nil
	}
	data, err := gen()
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func getBenchFixtures(tb testing.TB) benchFixtures {
	tb.Helper()
	dir := os.Getenv(benchEnvFixtureDir)
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
	} else {
		benchFixOnce.Do(func() {
			benchFixDir, benchFixErr = os.MkdirTemp("", "mozjpeg-bench-fixtures-*")
		})
		if benchFixErr != nil {
			tb.Fatal(benchFixErr)
		}
		dir = benchFixDir
	}

	fix := benchFixtures{
		smallPNG:    filepath.Join(dir, "small-256x256.png"),
		smallJPG:    filepath.Join(dir, "small-256x256.jpg"),
		photo3MPPNG: filepath.Join(dir, "photo-2000x1504.png"),
		photo3MPJPG: filepath.Join(dir, "photo-2000x1504.jpg"),
		ppm24MP:     filepath.Join(dir, "synthetic-6000x4000.ppm"),
	}

	var smallImg, bigImg *image.NRGBA
	getSmall := func() *image.NRGBA {
		if smallImg == nil {
			smallImg = makeSyntheticNRGBA(256, 256, true)
		}
		return smallImg
	}
	getBig := func() *image.NRGBA {
		if bigImg == nil {
			// 2000x1504 = 3.008 MP, both multiples of 16 for clean MCU alignment.
			bigImg = makeSyntheticNRGBA(2000, 1504, true)
		}
		return bigImg
	}

	encodePNG := func(img image.Image) ([]byte, error) {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	encodeJPG := func(img image.Image) ([]byte, error) {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	if err := writeFileIfMissing(fix.smallPNG, func() ([]byte, error) { return encodePNG(getSmall()) }); err != nil {
		tb.Fatalf("generate small PNG: %v", err)
	}
	if err := writeFileIfMissing(fix.smallJPG, func() ([]byte, error) { return encodeJPG(getSmall()) }); err != nil {
		tb.Fatalf("generate small JPEG: %v", err)
	}
	if err := writeFileIfMissing(fix.photo3MPPNG, func() ([]byte, error) { return encodePNG(getBig()) }); err != nil {
		tb.Fatalf("generate 3MP PNG: %v", err)
	}
	if err := writeFileIfMissing(fix.photo3MPJPG, func() ([]byte, error) { return encodeJPG(getBig()) }); err != nil {
		tb.Fatalf("generate 3MP JPEG: %v", err)
	}
	if err := writeFileIfMissing(fix.ppm24MP, func() ([]byte, error) { return makePPM24MP(6000, 4000), nil }); err != nil {
		tb.Fatalf("generate 24MP PPM: %v", err)
	}
	return fix
}

func checkOrRecordHash(tb testing.TB, key string, data []byte) {
	tb.Helper()
	file := os.Getenv(benchEnvHashesFile)
	mode := os.Getenv(benchEnvHashesMode)
	if file == "" || mode == "" {
		return
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])

	benchHashMu.Lock()
	defer benchHashMu.Unlock()

	hashes := map[string]string{}
	if raw, err := os.ReadFile(file); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &hashes); err != nil {
			tb.Fatalf("parse %s: %v", file, err)
		}
	}
	switch mode {
	case "record":
		if prev, ok := hashes[key]; ok && prev != got {
			tb.Fatalf("non-deterministic output for %s: prev=%s got=%s", key, prev, got)
		}
		hashes[key] = got
		raw, err := json.MarshalIndent(hashes, "", "  ")
		if err != nil {
			tb.Fatal(err)
		}
		tmp := fmt.Sprintf("%s.tmp.%d", file, os.Getpid())
		if err := os.WriteFile(tmp, raw, 0o644); err != nil {
			tb.Fatal(err)
		}
		if err := os.Rename(tmp, file); err != nil {
			tb.Fatal(err)
		}
	case "verify":
		want, ok := hashes[key]
		if !ok {
			tb.Fatalf("missing reference hash for %s in %s", key, file)
		}
		if got != want {
			tb.Fatalf("output SHA-256 mismatch for %s: got %s, want %s", key, got, want)
		}
	default:
		tb.Fatalf("unknown %s=%q (want record or verify)", benchEnvHashesMode, mode)
	}
}

func benchEnvWithCache(cacheHome string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "XDG_CACHE_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "XDG_CACHE_HOME="+cacheHome)
}

func runSubprocessBench(b *testing.B, hashKey string, cold bool, makeArgs func(outPath string) []string) {
	bin := getBenchBinary(b)
	root := b.TempDir()
	cacheHome := os.Getenv(benchEnvCacheDir)
	if cold || cacheHome == "" {
		cacheHome = filepath.Join(root, "cache")
	}
	if err := os.MkdirAll(cacheHome, 0o755); err != nil {
		b.Fatal(err)
	}
	env := benchEnvWithCache(cacheHome)

	if !cold {
		warmOut := filepath.Join(root, "warm.jpg")
		cmd := exec.Command(bin, makeArgs(warmOut)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("warmup %s: %v\n%s", hashKey, err, out)
		}
		_ = os.Remove(warmOut)
	}

	var totalCPU time.Duration
	var maxRSS int64
	var lastOutBytes int64
	var verified bool

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if cold {
			_ = os.RemoveAll(cacheHome)
			if err := os.MkdirAll(cacheHome, 0o755); err != nil {
				b.Fatal(err)
			}
		}
		outPath := filepath.Join(root, fmt.Sprintf("out-%d.jpg", i))
		cmd := exec.Command(bin, makeArgs(outPath)...)
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b.StartTimer()
		err := cmd.Run()
		b.StopTimer()
		if err != nil {
			b.Fatalf("run %s: %v\nstderr: %s", hashKey, err, stderr.String())
		}
		totalCPU += cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
		if rss := peakRSSBytes(cmd.ProcessState); rss > maxRSS {
			maxRSS = rss
		}
		data, err := os.ReadFile(outPath)
		if err != nil {
			b.Fatalf("read output %s: %v", outPath, err)
		}
		lastOutBytes = int64(len(data))
		if !verified {
			checkOrRecordHash(b, hashKey, data)
			verified = true
		}
		_ = os.Remove(outPath)
	}
	b.ReportMetric(float64(totalCPU.Nanoseconds())/float64(b.N), "cpu-ns/op")
	if maxRSS > 0 {
		b.ReportMetric(float64(maxRSS), "peak-rss-bytes")
	}
	b.ReportMetric(float64(lastOutBytes), "out-bytes")
}

func runNativeToolBench(b *testing.B, envVar, hashKey string, makeArgs func(outPath string) []string) {
	tool := os.Getenv(envVar)
	if tool == "" {
		b.Skipf("%s not set", envVar)
	}
	root := b.TempDir()
	// Warm page cache once.
	warmOut := filepath.Join(root, "warm.jpg")
	if out, err := exec.Command(tool, makeArgs(warmOut)...).CombinedOutput(); err != nil {
		b.Fatalf("native warmup %s: %v\n%s", hashKey, err, out)
	}
	_ = os.Remove(warmOut)

	var totalCPU time.Duration
	var maxRSS int64
	var lastOutBytes int64
	var verified bool

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		outPath := filepath.Join(root, fmt.Sprintf("out-%d.jpg", i))
		cmd := exec.Command(tool, makeArgs(outPath)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b.StartTimer()
		err := cmd.Run()
		b.StopTimer()
		if err != nil {
			b.Fatalf("native %s: %v\nstderr: %s", hashKey, err, stderr.String())
		}
		totalCPU += cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
		if rss := peakRSSBytes(cmd.ProcessState); rss > maxRSS {
			maxRSS = rss
		}
		data, err := os.ReadFile(outPath)
		if err != nil {
			b.Fatalf("read native output %s: %v", outPath, err)
		}
		lastOutBytes = int64(len(data))
		if !verified {
			checkOrRecordHash(b, hashKey, data)
			verified = true
		}
		_ = os.Remove(outPath)
	}
	b.ReportMetric(float64(totalCPU.Nanoseconds())/float64(b.N), "cpu-ns/op")
	if maxRSS > 0 {
		b.ReportMetric(float64(maxRSS), "peak-rss-bytes")
	}
	b.ReportMetric(float64(lastOutBytes), "out-bytes")
}

// Tier 1: CLI startup (cold vs warm compilation cache).

func BenchmarkStartupEncodeCold(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "StartupEncode", true, func(out string) []string {
		return []string{"-q", "85", "-o", out, fix.smallPNG}
	})
}

func BenchmarkStartupEncodeWarm(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "StartupEncode", false, func(out string) []string {
		return []string{"-q", "85", "-o", out, fix.smallPNG}
	})
}

func BenchmarkStartupTranCold(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "StartupTran", true, func(out string) []string {
		return []string{"tran", "--progressive", "-o", out, fix.smallJPG}
	})
}

func BenchmarkStartupTranWarm(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "StartupTran", false, func(out string) []string {
		return []string{"tran", "--progressive", "-o", out, fix.smallJPG}
	})
}

// Tier 2: End-to-end realistic 3 MP photo encodes (PNG and JPEG).

func BenchmarkEndToEndPNG3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "EndToEndPNG3MP", false, func(out string) []string {
		return []string{"-q", "85", "-o", out, fix.photo3MPPNG}
	})
}

func BenchmarkEndToEndJPEG3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "EndToEndJPEG3MP", false, func(out string) []string {
		return []string{"-q", "85", "-o", out, fix.photo3MPJPG}
	})
}

// Tier 3: 24 MP pure encoder (PPM pass-through) and native MozJPEG 4.1.1 reference.

func BenchmarkEncode24MPPPM(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "Encode24MPPPM", false, func(out string) []string {
		return []string{"-q", "85", "-o", out, fix.ppm24MP}
	})
}

func BenchmarkNativeEncode24MPPPM(b *testing.B) {
	fix := getBenchFixtures(b)
	runNativeToolBench(b, benchEnvNativeCjpeg, "Encode24MPPPM", func(out string) []string {
		return []string{"-quality", "85", "-progressive", "-sample", "2x2", "-outfile", out, fix.ppm24MP}
	})
}

// Tier 4: Lossless transforms (jpegtran) on 3 MP JPEG and native reference.

func BenchmarkTranProgressive3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "TranProgressive3MP", false, func(out string) []string {
		return []string{"tran", "--progressive", "-o", out, fix.photo3MPJPG}
	})
}

func BenchmarkTranRotate90_3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runSubprocessBench(b, "TranRotate90_3MP", false, func(out string) []string {
		return []string{"tran", "--rotate", "90", "-o", out, fix.photo3MPJPG}
	})
}

func BenchmarkNativeTranProgressive3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runNativeToolBench(b, benchEnvNativeTran, "TranProgressive3MP", func(out string) []string {
		return []string{"-copy", "all", "-progressive", "-outfile", out, fix.photo3MPJPG}
	})
}

func BenchmarkNativeTranRotate90_3MP(b *testing.B) {
	fix := getBenchFixtures(b)
	runNativeToolBench(b, benchEnvNativeTran, "TranRotate90_3MP", func(out string) []string {
		return []string{"-copy", "all", "-rotate", "90", "-outfile", out, fix.photo3MPJPG}
	})
}

// Keep colour import referenced when fixtures evolve.
var _ = color.NRGBA{}
