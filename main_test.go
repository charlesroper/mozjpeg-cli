package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/charlesroper/mozjpeg-cli/internal/wasm"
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
		"comment before magic":   append([]byte("# lead-in\nP6\n2 1\n255\n"), rgbPix(2, 1)...),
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
		"no args":               {},
		"two inputs":            {"a.ppm", "b.ppm"},
		"quality zero":          {"-", "-q", "0"},
		"quality too large":     {"-", "-q", "101"},
		"quality text":          {"-", "-q", "abc"},
		"unknown flag":          {"-", "--bogus"},
		"progressive+baseline":  {"-", "--progressive", "--baseline"},
		"invalid sample":        {"-", "--sample", "4:1:1"},
		"wasm flag":             {"-", "--wasm", "cjpeg.wasm"},
		"dashdash passthrough":  {"-", "--", "-baseline"},
		"help with bad quality": {"--help", "-q", "0"},
		"version with conflict": {"--version", "--progressive", "--baseline"},
		"empty output":          {"-", "-o", ""},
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

// sofInfo is the parsed JPEG start-of-frame segment.
type sofInfo struct {
	marker     byte // 0xC0 baseline, 0xC2 progressive
	components int
	sampling   []byte // per-component sampling byte (H<<4 | V)
}

func parseSOF(t *testing.T, jpeg []byte) sofInfo {
	t.Helper()
	if len(jpeg) < 4 || jpeg[0] != 0xFF || jpeg[1] != 0xD8 {
		t.Fatalf("not a JPEG: % x", jpeg[:min(4, len(jpeg))])
	}
	for i := 2; i+1 < len(jpeg); {
		if jpeg[i] != 0xFF {
			t.Fatalf("expected marker at %d, got % x", i, jpeg[i:i+2])
		}
		marker := jpeg[i+1]
		switch {
		case marker == 0xDA: // SOS: scan data follows; SOF must precede it.
			t.Fatal("reached SOS without a start-of-frame segment")
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD9): // standalone
			i += 2
			continue
		}
		if i+3 >= len(jpeg) {
			t.Fatal("truncated segment header")
		}
		segLen := int(jpeg[i+2])<<8 | int(jpeg[i+3])
		if marker == 0xC0 || marker == 0xC1 || marker == 0xC2 {
			p := i + 4 // precision, height(2), width(2), ncomponents, then per-component triples
			n := int(jpeg[p+5])
			info := sofInfo{marker: marker, components: n}
			for c := 0; c < n; c++ {
				info.sampling = append(info.sampling, jpeg[p+6+c*3+1])
			}
			return info
		}
		i += 2 + segLen
	}
	t.Fatal("no start-of-frame segment found")
	return sofInfo{}
}

func runCLI(t *testing.T, args []string, stdin []byte) ([]byte, int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, bytes.NewReader(stdin), &stdout, &stderr, false)
	return stdout.Bytes(), code, stderr.String()
}

func TestRunVersion(t *testing.T) {
	out, code, errStr := runCLI(t, []string{"--version"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0 (stderr=%q)", code, errStr)
	}
	if errStr != "" {
		t.Fatalf("stderr = %q, want empty", errStr)
	}
	sum := sha256.Sum256(wasm.ModuleBytes())
	for _, want := range []string{
		"mozjpeg", "4.1.1", "wazy version", "0.10.0", hex.EncodeToString(sum[:]),
		runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH,
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("version output %q does not contain %q", out, want)
		}
	}
}

func TestRunHelpMentionsNewFlags(t *testing.T) {
	out, code, _ := runCLI(t, []string{"-h"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	for _, want := range []string{"--progressive", "--baseline", "--sample", "--grayscale", "--background", "--strip", "--version"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("help %q does not mention %s", out, want)
		}
	}
}

func TestRunProgressiveVsBaselineMarkers(t *testing.T) {
	in := ppmBinary("P6", 16, 16, rgbPix(16, 16))
	prog, code, errStr := runCLI(t, []string{"-", "--progressive"}, in)
	if code != 0 {
		t.Fatalf("progressive code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, prog); sof.marker != 0xC2 {
		t.Fatalf("progressive SOF marker = FF%02X, want FFC2 (SOF2)", sof.marker)
	}
	// Flag after the positional input (pflag interspersed parsing).
	base, code, errStr := runCLI(t, []string{"-", "--baseline"}, in)
	if code != 0 {
		t.Fatalf("baseline code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, base); sof.marker != 0xC0 {
		t.Fatalf("baseline SOF marker = FF%02X, want FFC0 (SOF0)", sof.marker)
	}
	notProg, code, errStr := runCLI(t, []string{"-", "--progressive=false"}, in)
	if code != 0 {
		t.Fatalf("--progressive=false code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, notProg); sof.marker != 0xC0 {
		t.Fatalf("--progressive=false SOF marker = FF%02X, want FFC0 (SOF0)", sof.marker)
	}
}

func TestRunQualityAffectsFileSize(t *testing.T) {
	in := ppmBinary("P6", 32, 32, rgbPix(32, 32))
	sizes := map[string]int{}
	for _, q := range []string{"10", "85", "98"} {
		out, code, errStr := runCLI(t, []string{"-", "-q", q}, in)
		if code != 0 {
			t.Fatalf("q=%s code = %d, stderr = %q", q, code, errStr)
		}
		sizes[q] = len(out)
	}
	if !(sizes["10"] < sizes["85"] && sizes["85"] < sizes["98"]) {
		t.Fatalf("sizes by quality = %v, want strictly increasing in q", sizes)
	}
}

func TestRunGrayscaleAndSamplingTakeEffect(t *testing.T) {
	in := ppmBinary("P6", 16, 16, rgbPix(16, 16))
	gray, code, errStr := runCLI(t, []string{"-", "--grayscale"}, in)
	if code != 0 {
		t.Fatalf("grayscale code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, gray); sof.components != 1 {
		t.Fatalf("grayscale components = %d, want 1", sof.components)
	}
	for sample, want := range map[string]byte{"4:2:0": 0x22, "4:2:2": 0x21, "4:4:4": 0x11} {
		out, code, errStr := runCLI(t, []string{"-", "--sample", sample}, in)
		if code != 0 {
			t.Fatalf("sample %s code = %d, stderr = %q", sample, code, errStr)
		}
		sof := parseSOF(t, out)
		if sof.components != 3 || sof.sampling[0] != want {
			t.Fatalf("sample %s: components=%d sampling=% x, want 3 and first=%02X", sample, sof.components, sof.sampling, want)
		}
	}
}

func TestRunExplicitStdout(t *testing.T) {
	in := ppmBinary("P6", 2, 1, rgbPix(2, 1))
	out, code, errStr := runCLI(t, []string{"-", "-o", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if errStr != "" {
		t.Fatalf("stderr = %q, want empty", errStr)
	}
	if w, h := decodeDims(t, out); w != 2 || h != 1 {
		t.Fatalf("dimensions = %dx%d, want 2x1", w, h)
	}
}

func TestDefaultOutputTable(t *testing.T) {
	cases := map[string]string{
		"a.jpg":  "a.mozjpeg.jpg",
		"a.JPG":  "a.mozjpeg.jpg",
		"a.jpeg": "a.mozjpeg.jpg",
		"a.JPEG": "a.mozjpeg.jpg",
		"a.png":  "a.jpg",
		"a.PNG":  "a.jpg",
		"noext":  "noext.jpg",
	}
	for in, want := range cases {
		if got := defaultOutput(in); got != want {
			t.Fatalf("defaultOutput(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunRefusesOutputResolvingToInput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	orig := ppmBinary("P6", 1, 1, []byte{1, 2, 3})
	if err := os.WriteFile(in, orig, 0644); err != nil {
		t.Fatal(err)
	}
	t.Run("same path", func(t *testing.T) {
		_, code, _ := runCLI(t, []string{in, "-o", in}, nil)
		if code == 0 {
			t.Fatal("code = 0, want refusal")
		}
	})
	t.Run("symlink to input", func(t *testing.T) {
		link := filepath.Join(dir, "link.jpg")
		if err := os.Symlink(in, link); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		_, code, _ := runCLI(t, []string{in, "-o", link}, nil)
		if code == 0 {
			t.Fatal("code = 0, want refusal")
		}
	})
	data, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, orig) {
		t.Fatal("input was modified by refused runs")
	}
}

func TestRunForceInPlace(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	if err := os.WriteFile(in, ppmBinary("P6", 2, 1, rgbPix(2, 1)), 0644); err != nil {
		t.Fatal(err)
	}
	_, code, errStr := runCLI(t, []string{in, "-o", in, "--force"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	data, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := decodeDims(t, data); w != 2 || h != 1 {
		t.Fatalf("dimensions = %dx%d, want 2x1", w, h)
	}
}

func TestRunAtomicWritePermissionsAndCleanup(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.ppm")
	out := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, ppmBinary("P6", 2, 1, rgbPix(2, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	_, code, errStr := runCLI(t, []string{in, "-o", out}, nil)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	// Windows maps Chmod to the read-only bit only, so the reported
	// mode is ACL-derived (0666), not the chmodded 0644.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0644 {
			t.Fatalf("output perm = %04o, want 0644", perm)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 {
		t.Fatalf("dir entries = %v, want just input and output (no temp leftovers)", names)
	}
}

func FuzzParseFlags(f *testing.F) {
	for _, seed := range []string{
		"",
		"-q 85 input.ppm",
		"--quality=10 --baseline photo.ppm -o out.jpg",
		"--sample 4:4:4 --progressive -",
		"--progressive --baseline x",
		"-q 0 x",
		"--sample bogus x",
		"--version",
		"-h",
		"-o - -",
		"--background #000000 -",
		"--background bogus -",
		"--background= -h",
		"--wasm x input",
		"--grayscale --force input.ppm",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, spec string) {
		opts, _, err := parseFlags(strings.Fields(spec))
		if err != nil {
			return
		}
		if opts.quality < 1 || opts.quality > 100 {
			t.Fatalf("quality %d out of range for %q", opts.quality, spec)
		}
		switch opts.sample {
		case "4:2:0", "4:2:2", "4:4:4":
		default:
			t.Fatalf("sample %q invalid for %q", opts.sample, spec)
		}
		if opts.baseline && opts.progressive {
			t.Fatalf("progressive and baseline both set for %q", spec)
		}
		if opts.help || opts.showVersion {
			return
		}
		if opts.input == "" {
			t.Fatalf("empty input accepted for %q", spec)
		}
	})
}

func FuzzParseTranFlags(f *testing.F) {
	for _, seed := range []string{
		"",
		"--progressive -",
		"--rotate 90 --flip horizontal -",
		"--flip vertical --strip -",
		"--crop 16x16+0+0 -",
		"--crop 0x8+0+0 --help",
		"--rotate 45 -",
		"--flip sideways -",
		"--crop bogus -",
		"--help",
		"-o - --progressive -",
		"--progressive --rotate 270 --crop 8x8+0+0 in.jpg",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, spec string) {
		opts, _, err := parseTranFlags(strings.Fields(spec))
		if err != nil {
			return
		}
		switch opts.rotate {
		case 0, 90, 180, 270:
		default:
			t.Fatalf("rotate %d invalid for %q", opts.rotate, spec)
		}
		switch opts.flip {
		case "", "horizontal", "vertical":
		default:
			t.Fatalf("flip %q invalid for %q", opts.flip, spec)
		}
		if opts.cropSet {
			c := opts.crop
			const maxField = 1<<31 - 1
			if c.w <= 0 || c.h <= 0 || c.x < 0 || c.y < 0 ||
				c.w > maxField || c.h > maxField || c.x > maxField || c.y > maxField {
				t.Fatalf("crop %+v outside parser bounds for %q", c, spec)
			}
		}
		if opts.help {
			return
		}
		if opts.input == "" {
			t.Fatalf("empty input accepted for %q", spec)
		}
	})
}

func TestRunMissingInputFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{filepath.Join(t.TempDir(), "nope.ppm")}, bytes.NewReader(nil), &stdout, &stderr, false)
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stderr=%q)", code, stderr.String())
	}
}
