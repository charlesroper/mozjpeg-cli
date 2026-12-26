package wasm

import (
	"bytes"
	"image"
	_ "image/jpeg"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// onlyReader hides any Seek method: the guest must read PPM over a
// non-seekable WASI stdin (ADR 0003).
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func ppmP6(w, h int) []byte {
	pix := make([]byte, 0, w*h*3)
	for i := 0; i < w*h; i++ {
		pix = append(pix, byte(i*37), byte(i*91), byte(i*53))
	}
	var b bytes.Buffer
	b.WriteString("P6\n")
	b.WriteString(strconv.Itoa(w) + " " + strconv.Itoa(h) + "\n255\n")
	b.Write(pix)
	return b.Bytes()
}

func TestEncodePPMOverNonSeekableStdin(t *testing.T) {
	out, err := Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(out) < 4 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Fatalf("output does not start with JPEG SOI: % x", out[:min(4, len(out))])
	}
	if out[len(out)-2] != 0xFF || out[len(out)-1] != 0xD9 {
		t.Fatalf("output does not end with JPEG EOI: % x", out[len(out)-2:])
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 4 || cfg.Height != 2 {
		t.Fatalf("dimensions = %dx%d, want 4x2", cfg.Width, cfg.Height)
	}
}

func TestEncodePGMOverNonSeekableStdin(t *testing.T) {
	in := append([]byte("P5\n2 1\n255\n"), 10, 200)
	out, err := Encode(onlyReader{bytes.NewReader(in)}, "-quality", "85")
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 2 || cfg.Height != 1 {
		t.Fatalf("dimensions = %dx%d, want 2x1", cfg.Width, cfg.Height)
	}
}

func TestEncodeFailureReportsExitCodeAndStderr(t *testing.T) {
	truncated := append([]byte("P6\n4 2\n255\n"), 255, 0, 0)
	_, err := Encode(onlyReader{bytes.NewReader(truncated)}, "-quality", "85")
	if err == nil {
		t.Fatal("Encode(truncated PPM) succeeded, want error")
	}
	if !strings.Contains(err.Error(), "exit code 1") {
		t.Fatalf("error %q does not contain guest exit code", err)
	}
	if !strings.Contains(err.Error(), "Premature end of input file") {
		t.Fatalf("error %q does not contain captured stderr", err)
	}
}

func TestRunnerRejectsCorruptModule(t *testing.T) {
	for _, prog := range []string{"cjpeg", "jpegtran"} {
		if _, err := NewRunner([]byte("not a wasm module"), prog); err == nil {
			t.Fatalf("NewRunner(corrupt bytes, %q) succeeded, want error", prog)
		}
	}
}

func TestRunnerAcceptsInjectedModuleBytes(t *testing.T) {
	// Inject the module as read from disk, as a CI-rebuilt module
	// would be supplied, rather than the embedded copy.
	module, err := os.ReadFile("cjpeg.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(module, "cjpeg")
	if err != nil {
		t.Fatalf("NewRunner(ModuleBytes()): %v", err)
	}
	defer r.Close()
	out, err := r.Encode(onlyReader{bytes.NewReader(ppmP6(2, 2))}, "-quality", "85")
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(out) < 2 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Fatalf("output does not start with JPEG SOI")
	}
}

func TestTransformJPEGOverNonSeekableStdin(t *testing.T) {
	src, err := Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85", "-baseline")
	if err != nil {
		t.Fatalf("Encode fixture: %v", err)
	}
	out, err := Transform(onlyReader{bytes.NewReader(src)}, "-copy", "all", "-progressive")
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if len(out) < 4 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Fatalf("output does not start with JPEG SOI: % x", out[:min(4, len(out))])
	}
	if out[len(out)-2] != 0xFF || out[len(out)-1] != 0xD9 {
		t.Fatalf("output does not end with JPEG EOI: % x", out[len(out)-2:])
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 4 || cfg.Height != 2 {
		t.Fatalf("dimensions = %dx%d, want 4x2", cfg.Width, cfg.Height)
	}
}

func TestTransformFailureReportsExitCodeAndStderr(t *testing.T) {
	_, err := Transform(onlyReader{bytes.NewReader([]byte("hello world not jpeg"))}, "-copy", "all", "-progressive")
	if err == nil {
		t.Fatal("Transform(non-JPEG) succeeded, want error")
	}
	if !strings.Contains(err.Error(), "jpegtran exited with exit code 1") {
		t.Fatalf("error %q does not contain guest prog name and exit code", err)
	}
	if !strings.Contains(err.Error(), "Not a JPEG file") {
		t.Fatalf("error %q does not contain captured stderr", err)
	}
}

func TestRunnerAcceptsInjectedJpegtranModuleBytes(t *testing.T) {
	module, err := os.ReadFile("jpegtran.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(module, "jpegtran")
	if err != nil {
		t.Fatalf("NewRunner(jpegtran module): %v", err)
	}
	defer r.Close()
	src, err := Encode(onlyReader{bytes.NewReader(ppmP6(2, 2))}, "-quality", "85", "-baseline")
	if err != nil {
		t.Fatalf("Encode fixture: %v", err)
	}
	out, err := r.Transform(onlyReader{bytes.NewReader(src)}, "-copy", "all", "-progressive")
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if len(out) < 2 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Fatalf("output does not start with JPEG SOI")
	}
}

func TestDiskCompilationCachePopulatesReusesAndFallsBack(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "wasm-cache")

	// First runner populates the disk cache.
	r1, err := newRunnerWithCacheDir(embedded, "cjpeg", cacheDir)
	if err != nil {
		t.Fatalf("first newRunnerWithCacheDir: %v", err)
	}
	out1, err := r1.Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
	r1.Close()
	if err != nil {
		t.Fatalf("first Encode: %v", err)
	}

	var cacheFilePaths []string
	if err := filepath.WalkDir(cacheDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			cacheFilePaths = append(cacheFilePaths, p)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk cache dir: %v", err)
	}
	if len(cacheFilePaths) == 0 {
		t.Fatalf("expected non-empty disk compilation cache under %s", cacheDir)
	}

	// Second fresh runner reuses the cached compilation and produces byte-identical output.
	r2, err := newRunnerWithCacheDir(embedded, "cjpeg", cacheDir)
	if err != nil {
		t.Fatalf("second newRunnerWithCacheDir: %v", err)
	}
	out2, err := r2.Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
	r2.Close()
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("cached runner output differs from cold runner output")
	}

	// Corrupt cache entries fall back silently to in-memory compilation.
	// Mirror the versioned cache layout in a fresh directory because wazy
	// mmaps cache entries on Windows (where overwriting an open mapping fails).
	corruptDir := filepath.Join(t.TempDir(), "corrupt-cache")
	for _, p := range cacheFilePaths {
		rel, err := filepath.Rel(cacheDir, p)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(corruptDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte("corrupt-cache-entry"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rCorrupt, err := newRunnerWithCacheDir(embedded, "cjpeg", corruptDir)
	if err != nil {
		t.Fatalf("corrupt-cache newRunnerWithCacheDir: %v", err)
	}
	outCorrupt, err := rCorrupt.Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
	rCorrupt.Close()
	if err != nil {
		t.Fatalf("corrupt-cache Encode: %v", err)
	}
	if !bytes.Equal(out1, outCorrupt) {
		t.Fatalf("corrupt-cache runner output differs from cold runner output")
	}

	// Existing read-only cache directory (where NewCompilationCacheWithDir
	// succeeds but CompileModule cannot write) falls back silently to in-memory.
	// Root bypasses POSIX 0555 permissions, so skip the chmod sub-check under euid 0.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "ro-cache")
		// Mirror the exact wazy versioned subdirectory created above, emptied and chmod 0555.
		subRel, err := filepath.Rel(cacheDir, filepath.Dir(cacheFilePaths[0]))
		if err != nil {
			t.Fatal(err)
		}
		roSub := filepath.Join(roDir, subRel)
		if err := os.MkdirAll(roSub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roSub, 0o555); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(roSub, 0o755) }()

		rRO, err := newRunnerWithCacheDir(embedded, "cjpeg", roDir)
		if err != nil {
			t.Fatalf("read-only cache newRunnerWithCacheDir: %v", err)
		}
		outRO, err := rRO.Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
		rRO.Close()
		if err != nil {
			t.Fatalf("read-only cache Encode: %v", err)
		}
		if !bytes.Equal(out1, outRO) {
			t.Fatalf("read-only cache runner output differs from cold runner output")
		}
	}

	// Unwritable cache path (regular file instead of dir) falls back silently to in-memory.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r3, err := newRunnerWithCacheDir(embedded, "cjpeg", filepath.Join(blocker, "wasm-cache"))
	if err != nil {
		t.Fatalf("fallback newRunnerWithCacheDir: %v", err)
	}
	out3, err := r3.Encode(onlyReader{bytes.NewReader(ppmP6(4, 2))}, "-quality", "85")
	r3.Close()
	if err != nil {
		t.Fatalf("fallback Encode: %v", err)
	}
	if !bytes.Equal(out1, out3) {
		t.Fatalf("fallback runner output differs from cold runner output")
	}
}
