package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestBinarySmoke builds the mozjpeg binary and exercises it as a
// black box: --help, --version, stdin-to-stdout encoding, and
// file-to-file encoding. CI runs it on Linux, macOS and Windows.
func TestBinarySmoke(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mozjpeg")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// No -trimpath: reuses the package cache from the test build
	// instead of recompiling every dependency for this subprocess.
	build := exec.Command("go", "build", "-o", bin, ".")
	var buildOut bytes.Buffer
	build.Stdout = &buildOut
	build.Stderr = &buildOut
	if err := build.Run(); err != nil {
		t.Fatalf("go build: %v\n%s", err, buildOut.String())
	}

	run := func(stdin []byte, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, args...)
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s %v: %v (stderr=%q)", bin, args, err, stderr.String())
		}
		return stdout.Bytes()
	}
	checkJPEG := func(data []byte) {
		t.Helper()
		if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 || data[len(data)-2] != 0xFF || data[len(data)-1] != 0xD9 {
			t.Fatalf("output is not a JPEG (SOI/EOI): %x...", data[:min(8, len(data))])
		}
	}

	if out := string(run(nil, "--help")); !strings.Contains(out, "Usage: mozjpeg") {
		t.Fatalf("--help output = %q, want usage text", out)
	}
	if out := string(run(nil, "--version")); !strings.Contains(out, "mozjpeg ") {
		t.Fatalf("--version output = %q, want version text", out)
	}

	checkJPEG(run(ppmBinary("P6", 4, 2, rgbPix(4, 2)), "-"))

	inPath := filepath.Join(dir, "photo.ppm")
	outPath := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(inPath, ppmBinary("P6", 4, 2, rgbPix(4, 2)), 0644); err != nil {
		t.Fatal(err)
	}
	run(nil, inPath, "-o", outPath)
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	checkJPEG(data)
	if w, h := decodeDims(t, data); w != 4 || h != 2 {
		t.Fatalf("dimensions = %dx%d, want 4x2", w, h)
	}

	// The shipped binary must also embed jpegtran.wasm: re-pack the
	// encoded JPEG as progressive over stdin/stdout.
	prog := run(data, "tran", "--progressive", "-")
	checkJPEG(prog)
	if sof := parseSOF(t, prog); sof.marker != 0xC2 {
		t.Fatalf("tran output SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	if w, h := decodeDims(t, prog); w != 4 || h != 2 {
		t.Fatalf("tran dimensions = %dx%d, want 4x2", w, h)
	}
}
