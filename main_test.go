package main

import (
	"bytes"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func ppmBinary(magic string, w, h int, pix []byte) []byte {
	var b bytes.Buffer
	b.WriteString(magic + "\n" + strconv.Itoa(w) + " " + strconv.Itoa(h) + "\n255\n")
	b.Write(pix)
	return b.Bytes()
}

func rgbPix(w, h int) []byte {
	pix := make([]byte, 0, w*h*3)
	for i := 0; i < w*h; i++ {
		pix = append(pix, byte(i*37), byte(i*91), byte(i*53))
	}
	return pix
}

func decodeDims(t *testing.T, jpeg []byte) (int, int) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(jpeg))
	if err != nil {
		t.Fatalf("output is not a decodable JPEG: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("format = %q, want jpeg", format)
	}
	return cfg.Width, cfg.Height
}

func TestRunEncodesPPMFileToOutputPath(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	out := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, ppmBinary("P6", 4, 2, rgbPix(4, 2)), 0644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{in, "-o", out}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("Run code = %d, stderr = %q", code, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("success must be silent, stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := decodeDims(t, data); w != 4 || h != 2 {
		t.Fatalf("dimensions = %dx%d, want 4x2", w, h)
	}
}

func TestRunEncodesPGMFromStdinToStdout(t *testing.T) {
	in := ppmBinary("P5", 2, 1, []byte{10, 200})
	var stdout, stderr bytes.Buffer
	code := Run([]string{"-"}, bytes.NewReader(in), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("Run code = %d, stderr = %q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if w, h := decodeDims(t, stdout.Bytes()); w != 2 || h != 1 {
		t.Fatalf("dimensions = %dx%d, want 2x1", w, h)
	}
}

func TestRunAcceptsHeaderEdgeCases(t *testing.T) {
	cases := map[string][]byte{
		"comment after maxval":   append([]byte("P6\n2 1\n255# hello\n"), rgbPix(2, 1)...),
		"comment between tokens": append([]byte("P6\n# a comment\n2 1\n255\n"), rgbPix(2, 1)...),
		"CRLF header":            append([]byte("P6\r\n2 1\r\n255\r\n"), rgbPix(2, 1)...),
		// Separator is a lone CR; the 0x0A after it is the first raster byte.
		"CR separator, LF raster byte": append([]byte("P6\n1 1\n255\r"), '\n', 0, 0),
		"16-bit maxval":                append([]byte("P6\n1 1\n65535\n"), 0xFF, 0xFF, 0x00, 0x00, 0x80, 0x00),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"-"}, bytes.NewReader(in), &stdout, &stderr, false)
			if code != 0 {
				t.Fatalf("code = %d, want 0 (stderr=%q)", code, stderr.String())
			}
		})
	}
}

func TestRunRejectsInvalidBinaryPPM(t *testing.T) {
	cases := map[string][]byte{
		"ascii P3":       ppmBinary("P3", 1, 1, []byte("255 0 0\n")),
		"truncated":      ppmBinary("P6", 4, 2, []byte{255, 0, 0}),
		"zero maxval":    []byte("P6\n1 1\n0\n\x00\x00\x00"),
		"empty":          {},
		"garbage":        []byte("hello world"),
		"missing raster": []byte("P6\n1 1\n255\n"),
		"over 100 MP":    []byte("P6\n10001 10000\n255\n\x01\x02\x03"),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"-"}, bytes.NewReader(in), &stdout, &stderr, false)
			if code != 2 {
				t.Fatalf("code = %d, want 2 (stderr=%q)", code, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatal("stdout must be empty on failure")
			}
			if stderr.Len() == 0 {
				t.Fatal("stderr must explain the failure")
			}
		})
	}
}

func TestRunUsageErrors(t *testing.T) {
	valid := ppmBinary("P6", 1, 1, []byte{1, 2, 3})
	cases := map[string][]string{
		"no args":           {},
		"two inputs":        {"a.ppm", "b.ppm"},
		"quality zero":      {"-", "-q", "0"},
		"quality too large": {"-", "-q", "101"},
		"quality text":      {"-", "-q", "abc"},
		"unknown flag":      {"-", "--bogus"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(args, bytes.NewReader(valid), &stdout, &stderr, false)
			if code != 1 {
				t.Fatalf("code = %d, want 1 (stderr=%q)", code, stderr.String())
			}
			if stderr.Len() == 0 {
				t.Fatal("usage errors must be reported on stderr")
			}
		})
	}
}

func TestRunRefusesBinaryStdoutToTTY(t *testing.T) {
	valid := ppmBinary("P6", 1, 1, []byte{1, 2, 3})
	var stdout, stderr bytes.Buffer
	code := Run([]string{"-"}, bytes.NewReader(valid), &stdout, &stderr, true)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatal("no binary output may reach a TTY")
	}
}

func TestRunRefusesToOverwriteExistingOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	out := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, ppmBinary("P6", 1, 1, []byte{1, 2, 3}), 0644); err != nil {
		t.Fatal(err)
	}
	sentinel := []byte("do not clobber")
	if err := os.WriteFile(out, sentinel, 0644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{in, "-o", out}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stderr=%q)", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, sentinel) {
		t.Fatalf("existing output was modified: %q", data)
	}
}

func TestRunForceOverwritesExistingOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	out := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, ppmBinary("P6", 1, 1, []byte{1, 2, 3}), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{in, "-o", out, "--force"}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	decodeDims(t, data)
}

func TestRunDefaultOutputNaming(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	if err := os.WriteFile(in, ppmBinary("P6", 1, 1, []byte{1, 2, 3}), 0644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{in}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "photo.jpg")); err != nil {
		t.Fatalf("expected photo.jpg alongside input: %v", err)
	}
	if !strings.Contains(defaultOutput(filepath.Join(dir, "a.jpeg")), ".mozjpeg.jpg") {
		t.Fatalf("jpeg input naming = %q, want .mozjpeg.jpg suffix", defaultOutput(filepath.Join(dir, "a.jpeg")))
	}
}

func TestRunHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--help"}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "quality") {
		t.Fatalf("help output %q does not mention quality flag", stdout.String())
	}
}

func TestRunMissingInputFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{filepath.Join(t.TempDir(), "nope.ppm")}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stderr=%q)", code, stderr.String())
	}
}
