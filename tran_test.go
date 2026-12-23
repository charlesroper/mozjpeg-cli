package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charlesroper/mozjpeg-cli/internal/wasm"
)

// baselineJPEG encodes a fixed PPM through the real encode path as a
// baseline JPEG, the input tran must re-pack.
func baselineJPEG(t *testing.T) []byte {
	t.Helper()
	out, code, errStr := runCLI(t, []string{"-", "--baseline"}, ppmBinary("P6", 32, 16, rgbPix(32, 16)))
	if code != 0 {
		t.Fatalf("encode baseline fixture: code=%d stderr=%q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC0 {
		t.Fatalf("fixture SOF marker = FF%02X, want FFC0 (baseline)", sof.marker)
	}
	return out
}

func sameDecodedPixels(t *testing.T, a, b []byte) {
	t.Helper()
	decode := func(data []byte) image.Image {
		img, format, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode JPEG: %v", err)
		}
		if format != "jpeg" {
			t.Fatalf("format = %q, want jpeg", format)
		}
		return img
	}
	ia, ib := decode(a), decode(b)
	if ia.Bounds() != ib.Bounds() {
		t.Fatalf("bounds = %v, want %v", ib.Bounds(), ia.Bounds())
	}
	bd := ia.Bounds()
	for y := bd.Min.Y; y < bd.Max.Y; y++ {
		for x := bd.Min.X; x < bd.Max.X; x++ {
			pa := color.NRGBAModel.Convert(ia.At(x, y)).(color.NRGBA)
			pb := color.NRGBAModel.Convert(ib.At(x, y)).(color.NRGBA)
			if pa != pb {
				t.Fatalf("pixel (%d,%d) = %v, want %v (unchanged)", x, y, pb, pa)
			}
		}
	}
}

func TestTranProgressiveRepacksBaselinePixelsUnchanged(t *testing.T) {
	in := baselineJPEG(t)
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if errStr != "" {
		t.Fatalf("stderr = %q, want empty", errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	if w, h := decodeDims(t, out); w != 32 || h != 16 {
		t.Fatalf("dimensions = %dx%d, want 32x16", w, h)
	}
	sameDecodedPixels(t, in, out)
}

func TestTranBareIsUsageError(t *testing.T) {
	in := baselineJPEG(t)
	for name, args := range map[string][]string{
		"bare tran":             {"tran"},
		"input but no op":       {"tran", "-"},
		"op but no input":       {"tran", "--progressive"},
		"unknown flag":          {"tran", "--progressive", "--bogus", "-"},
		"bad progressive value": {"tran", "--progressive=maybe", "-"},
	} {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, args, in)
			if code != 1 {
				t.Fatalf("code = %d, want 1 (stderr=%q)", code, errStr)
			}
			if len(out) != 0 {
				t.Fatal("stdout must be empty on usage error")
			}
			if errStr == "" {
				t.Fatal("usage error must explain itself on stderr")
			}
		})
	}
}

func TestTranProgressiveAlreadyProgressiveSucceeds(t *testing.T) {
	in, code, errStr := runCLI(t, []string{"-"}, ppmBinary("P6", 32, 16, rgbPix(32, 16)))
	if code != 0 {
		t.Fatalf("encode progressive fixture: code=%d stderr=%q", code, errStr)
	}
	if sof := parseSOF(t, in); sof.marker != 0xC2 {
		t.Fatalf("fixture SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	sameDecodedPixels(t, in, out)
}

func TestTranRejectsNonJPEGByContent(t *testing.T) {
	png := pngWithChunks(t, 4, 4, func(x, y int) (byte, byte, byte) {
		return 10, 20, 30
	}, nil)
	cases := map[string][]byte{
		"png":      png,
		"ppm":      ppmBinary("P6", 1, 1, []byte{1, 2, 3}),
		"pgm":      ppmBinary("P5", 1, 1, []byte{7}),
		"text":     []byte("hello world not jpeg"),
		"empty":    {},
		"one byte": {0xFF},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
			if code != 2 {
				t.Fatalf("code = %d, want 2 (stderr=%q)", code, errStr)
			}
			if len(out) != 0 {
				t.Fatal("stdout must be empty on rejection")
			}
			if !strings.Contains(errStr, "JPEG") {
				t.Fatalf("stderr = %q, want it to name JPEG as supported", errStr)
			}
		})
	}
}

func TestTranTruncatedJPEGGoesToGuest(t *testing.T) {
	in := baselineJPEG(t)[:40]
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stderr=%q)", code, errStr)
	}
	if len(out) != 0 {
		t.Fatal("stdout must be empty on guest failure")
	}
	if !strings.Contains(errStr, "jpegtran") || !strings.Contains(errStr, "exit code 1") {
		t.Fatalf("stderr = %q, want guest prog name and exit code", errStr)
	}
}

func TestTranPreservesMetadataByDefault(t *testing.T) {
	// jpegtran's own default copies comments only; tran must pass
	// -copy all so APP segments are never silently dropped.
	img := solidNRGBA(16, 16, color.NRGBA{30, 120, 200, 255})
	exif := append([]byte("Exif\x00\x00"), []byte("EXIFUNIQUE")...)
	in := jpegWithAppSegments(t, img, rawAppSegment(0xE1, exif))
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if !bytes.Contains(out, []byte("EXIFUNIQUE")) {
		t.Fatal("output lost the EXIF APP1 segment (want -copy all)")
	}
}

func TestTranAcceptsGrayscaleAndCMYK(t *testing.T) {
	gray, code, errStr := runCLI(t, []string{"-", "--grayscale"}, ppmBinary("P6", 16, 16, rgbPix(16, 16)))
	if code != 0 {
		t.Fatalf("encode grayscale fixture: code=%d stderr=%q", code, errStr)
	}
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, gray)
	if code != 0 {
		t.Fatalf("grayscale tran: code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.components != 1 {
		t.Fatalf("grayscale output components = %d, want 1", sof.components)
	}

	cmyk, err := os.ReadFile(filepath.Join("testdata", "cmyk.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	out, code, errStr = runCLI(t, []string{"tran", "--progressive", "-"}, cmyk)
	if code != 0 {
		t.Fatalf("cmyk tran: code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.components != 4 {
		t.Fatalf("cmyk output components = %d, want 4", sof.components)
	}
}

func TestTranDefaultOutputName(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	orig := baselineJPEG(t)
	if err := os.WriteFile(in, orig, 0644); err != nil {
		t.Fatal(err)
	}
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", in}, nil)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if len(out) != 0 {
		t.Fatal("file output must not write to stdout")
	}
	data, err := os.ReadFile(filepath.Join(dir, "photo.tran.jpg"))
	if err != nil {
		t.Fatalf("expected photo.tran.jpg alongside input: %v", err)
	}
	if sof := parseSOF(t, data); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	after, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, orig) {
		t.Fatal("input file was modified")
	}
	for in, want := range map[string]string{
		"a.jpg":  "a.tran.jpg",
		"a.JPEG": "a.tran.jpg",
		"a.png":  "a.tran.jpg",
		"noext":  "noext.tran.jpg",
	} {
		if got := defaultTranOutput(in); got != want {
			t.Fatalf("defaultTranOutput(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranExplicitOutputDashWritesStdout(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, baselineJPEG(t), 0644); err != nil {
		t.Fatal(err)
	}
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-o", "-", in}, nil)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
}

func TestTranRefusesBinaryStdoutToTTY(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"tran", "--progressive", "-"}, bytes.NewReader(baselineJPEG(t)), &stdout, &stderr, true)
	if code != 1 {
		t.Fatalf("code = %d, want 1 (stderr=%q)", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatal("no binary output may reach a TTY")
	}
}

func TestTranRefusesExistingAndSameAsInputWithoutForce(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	orig := baselineJPEG(t)
	if err := os.WriteFile(in, orig, 0644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "photo.tran.jpg")
	sentinel := []byte("do not clobber")
	if err := os.WriteFile(outPath, sentinel, 0644); err != nil {
		t.Fatal(err)
	}
	_, code, _ := runCLI(t, []string{"tran", "--progressive", in}, nil)
	if code != 2 {
		t.Fatalf("existing default output: code = %d, want 2", code)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, sentinel) {
		t.Fatal("existing output was modified by refused run")
	}

	_, code, _ = runCLI(t, []string{"tran", "--progressive", "-o", in, in}, nil)
	if code != 2 {
		t.Fatalf("same-as-input: code = %d, want 2", code)
	}
	after, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, orig) {
		t.Fatal("input was modified by refused run")
	}
}

func TestTranForceOverwritesExistingAndInput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	orig := baselineJPEG(t)
	if err := os.WriteFile(in, orig, 0644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "photo.tran.jpg")
	if err := os.WriteFile(outPath, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	_, code, errStr := runCLI(t, []string{"tran", "--progressive", "--force", in}, nil)
	if code != 0 {
		t.Fatalf("force existing: code = %d, stderr = %q", code, errStr)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if sof := parseSOF(t, data); sof.marker != 0xC2 {
		t.Fatalf("forced output SOF marker = FF%02X, want FFC2", sof.marker)
	}

	_, code, errStr = runCLI(t, []string{"tran", "--progressive", "--force", "-o", in, in}, nil)
	if code != 0 {
		t.Fatalf("force in place: code = %d, stderr = %q", code, errStr)
	}
	data, err = os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if sof := parseSOF(t, data); sof.marker != 0xC2 {
		t.Fatalf("in-place output SOF marker = FF%02X, want FFC2", sof.marker)
	}
}

func TestTranBareWritesNoOutputFile(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, baselineJPEG(t), 0644); err != nil {
		t.Fatal(err)
	}
	_, code, _ := runCLI(t, []string{"tran", in}, nil)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "photo.jpg" {
		t.Fatalf("dir entries after bare tran = %v, want only the input", entries)
	}
}

func TestTranHelpShowsOnlyTranFlags(t *testing.T) {
	for _, args := range [][]string{{"tran", "--help"}, {"tran", "-h"}} {
		out, code, _ := runCLI(t, args, nil)
		if code != 0 {
			t.Fatalf("%v: code = %d, want 0", args, code)
		}
		for _, want := range []string{"Usage: mozjpeg tran", "--progressive", "--rotate", "90, 180 or 270", "clockwise", "--flip", "horizontal", "vertical", "--crop", "WxH+X+Y", "--strip", "-o", "--output", ".tran.jpg", "--force", "-h", "--help"} {
			if !strings.Contains(string(out), want) {
				t.Fatalf("%v help %q does not mention %s", args, out, want)
			}
		}
		for _, banned := range []string{"--quality", "--baseline", "--sample", "in place"} {
			if strings.Contains(string(out), banned) {
				t.Fatalf("%v help %q must not mention encode flag %s", args, out, banned)
			}
		}
	}
}

func TestRootHelpListsTran(t *testing.T) {
	out, code, _ := runCLI(t, []string{"--help"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	if !strings.Contains(string(out), "mozjpeg tran") {
		t.Fatalf("root help %q does not list the tran subcommand", out)
	}
}

func TestRunVersionReportsJpegtranModule(t *testing.T) {
	out, code, errStr := runCLI(t, []string{"--version"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0 (stderr=%q)", code, errStr)
	}
	sum := sha256.Sum256(wasm.JpegtranModuleBytes())
	sumHex := hex.EncodeToString(sum[:])
	encSum := sha256.Sum256(wasm.ModuleBytes())
	for _, want := range []string{"cjpeg.wasm sha256 " + hex.EncodeToString(encSum[:]), "jpegtran.wasm sha256 " + sumHex} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("version output %q does not contain %q", out, want)
		}
	}
}
