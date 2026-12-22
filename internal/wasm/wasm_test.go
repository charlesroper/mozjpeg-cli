package wasm

import (
	"bytes"
	"image"
	_ "image/jpeg"
	"io"
	"os"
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
