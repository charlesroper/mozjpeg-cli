package main

import (
	"bytes"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cropFixturePixels is a deterministic per-pixel pattern: neighbouring
// pixels differ, so an off-by-one sub-rectangle cannot pass by luck.
func cropFixturePixels(w, h int) []byte {
	pix := make([]byte, 0, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pix = append(pix, byte(x*7+y*13), byte(x*3+y*11+40), byte(x*5+y*17+80))
		}
	}
	return pix
}

// encodeCropFixture encodes the pattern through the real encode path
// so the sampling grid (and therefore the MCU size) is deterministic.
func encodeCropFixture(t *testing.T, w, h int, encodeArgs ...string) []byte {
	t.Helper()
	args := append([]string{"-", "-q", "100"}, encodeArgs...)
	out, code, errStr := runCLI(t, args, ppmBinary("P6", w, h, cropFixturePixels(w, h)))
	if code != 0 {
		t.Fatalf("encode crop fixture: code=%d stderr=%q", code, errStr)
	}
	return out
}

func cropSubRect(src []color.NRGBA, sw, x, y, cw, ch int) []color.NRGBA {
	out := make([]color.NRGBA, 0, cw*ch)
	for yy := y; yy < y+ch; yy++ {
		out = append(out, src[yy*sw+x:yy*sw+x+cw]...)
	}
	return out
}

// assertCropPixelsWithin checks decoded pixels against want with a
// per-channel tolerance. Geometric transforms transpose/flip DCT coefficients
// within blocks, and integer IDCT rounding is not perfectly
// symmetric under transpose/flip, so a lossless guest transform can
// decode a few levels from the rearranged decoded source (crop
// alone preserves decoded pixels exactly). A wrong arrangement
// (shifted, swapped axes, destination-frame crop) differs by far
// more than this tolerance on the pattern fixture.
func assertCropPixelsWithin(t *testing.T, jpeg []byte, wantW, wantH int, want []color.NRGBA, tol int) {
	t.Helper()
	gw, gh, got := decodePixels(t, jpeg)
	if gw != wantW || gh != wantH {
		t.Fatalf("dimensions = %dx%d, want %dx%d", gw, gh, wantW, wantH)
	}
	if len(got) != len(want) {
		t.Fatalf("pixel count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		d := func(a, b byte) int {
			if a > b {
				return int(a) - int(b)
			}
			return int(b) - int(a)
		}
		if d(got[i].R, want[i].R) > tol || d(got[i].G, want[i].G) > tol || d(got[i].B, want[i].B) > tol {
			t.Fatalf("pixel %d (x=%d,y=%d) = %v, want %v within %d levels (rearranged source)",
				i, i%gw, i/gw, got[i], want[i], tol)
		}
	}
}

func assertCropPixels(t *testing.T, jpeg []byte, wantW, wantH int, want []color.NRGBA) {
	t.Helper()
	assertCropPixelsWithin(t, jpeg, wantW, wantH, want, 0)
}

func TestTranCropAlignedMatchesSourceSubRectangle(t *testing.T) {
	cases := []struct {
		name       string
		w, h       int
		encodeArgs []string
		wantSample byte // first component sampling byte, 0 = unchecked
		crop       string
		cw, ch     int
		x, y       int
	}{
		{"baseline 4:4:4", 48, 32, []string{"--baseline", "--sample", "4:4:4"}, 0x11, "16x8+16+8", 16, 8, 16, 8},
		{"progressive 4:4:4", 48, 32, []string{"--sample", "4:4:4"}, 0x11, "24x16+8+16", 24, 16, 8, 16},
		{"baseline 4:2:0", 32, 32, []string{"--baseline", "--sample", "4:2:0"}, 0x22, "16x16+16+16", 16, 16, 16, 16},
		{"progressive 4:2:0", 32, 32, []string{"--sample", "4:2:0"}, 0x22, "16x16+0+0", 16, 16, 0, 0},
		// The encode path writes sampling 0x22 for this grayscale
		// fixture, but a 1-component image's grid is always 8x8, so
		// an 8-wide crop at x=8 is aligned (it would not be on a
		// 16x16 grid).
		{"grayscale", 32, 16, []string{"--grayscale"}, 0x22, "16x8+8+8", 16, 8, 8, 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := encodeCropFixture(t, tc.w, tc.h, tc.encodeArgs...)
			if tc.wantSample != 0 {
				if sof := parseSOF(t, in); len(sof.sampling) == 0 || sof.sampling[0] != tc.wantSample {
					t.Fatalf("fixture sampling = % x, want first byte %02X", sof.sampling, tc.wantSample)
				}
			}
			sw, _, src := decodePixels(t, in)
			out, code, errStr := runCLI(t, []string{"tran", "--crop", tc.crop, "-"}, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			assertCropPixels(t, out, tc.cw, tc.ch, cropSubRect(src, sw, tc.x, tc.y, tc.cw, tc.ch))
		})
	}
}

func TestTranCropMisalignedIsUsageErrorAndWritesNothing(t *testing.T) {
	// 4:4:4 grid is 8x8; each case misaligns exactly one field.
	run := func(t *testing.T, in []byte, crop string) {
		t.Helper()
		out, code, errStr := runCLI(t, []string{"tran", "--crop", crop, "-"}, in)
		if code != 1 {
			t.Fatalf("crop %q: code = %d, want 1 (stderr=%q)", crop, code, errStr)
		}
		if len(out) != 0 {
			t.Fatalf("crop %q: stdout must be empty on usage error", crop)
		}
		if errStr == "" {
			t.Fatalf("crop %q: usage error must explain itself on stderr", crop)
		}
	}
	in444 := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	for _, crop := range []string{
		"12x8+0+0",  // width
		"8x12+0+0",  // height
		"8x8+4+0",   // x offset
		"8x8+0+4",   // y offset
		"8x8+24+25", // y offset near edge
	} {
		run(t, in444, crop)
	}
	// 4:2:0 grid is 16x16: an 8-wide crop is aligned to 8 but not to the MCU.
	in420 := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:2:0")
	for _, crop := range []string{"8x16+0+0", "16x8+0+0", "16x16+8+0", "16x16+0+8"} {
		run(t, in420, crop)
	}

	// Misaligned crop is rejected before output creation/modification,
	// including when --force would otherwise overwrite, and wins over
	// the existing-output refusal (exit 1, not 2).
	dir := t.TempDir()
	inPath := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(inPath, in444, 0644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "out.jpg")
	_, code, _ := runCLI(t, []string{"tran", "--crop", "12x8+0+0", "-o", outPath, inPath}, nil)
	if code != 1 {
		t.Fatalf("misaligned to absent output: code = %d, want 1", code)
	}
	if _, err := os.Lstat(outPath); !os.IsNotExist(err) {
		t.Fatalf("misaligned crop created output (stat err = %v)", err)
	}
	sentinel := []byte("do not clobber")
	if err := os.WriteFile(outPath, sentinel, 0644); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{{}, {"--force"}} {
		args := append([]string{"tran", "--crop", "12x8+0+0", "-o", outPath}, extra...)
		args = append(args, inPath)
		_, code, _ := runCLI(t, args, nil)
		if code != 1 {
			t.Fatalf("misaligned with existing output %v: code = %d, want 1", extra, code)
		}
		data, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, sentinel) {
			t.Fatal("misaligned crop modified pre-existing output file")
		}
	}
}

func TestTranCropOutOfBoundsIsUsageError(t *testing.T) {
	in := encodeCropFixture(t, 32, 16, "--baseline", "--sample", "4:4:4")
	for _, crop := range []string{
		"16x8+24+0", // x+w beyond width
		"8x16+0+8",  // y+h beyond height
		"8x8+32+0",  // x at right edge, positive width beyond
		"8x8+0+16",  // y at bottom edge
		"0x8+0+0",   // zero width
		"8x0+0+0",   // zero height
		"64x8+0+0",  // width alone beyond image
		"8x8+24+16", // y+h beyond and y at edge
	} {
		out, code, errStr := runCLI(t, []string{"tran", "--crop", crop, "-"}, in)
		if code != 1 {
			t.Fatalf("crop %q: code = %d, want 1 (stderr=%q)", crop, code, errStr)
		}
		if len(out) != 0 {
			t.Fatalf("crop %q: stdout must be empty on usage error", crop)
		}
		if errStr == "" {
			t.Fatalf("crop %q: usage error must explain itself on stderr", crop)
		}
	}
}

func TestTranCropMalformedGrammarIsUsageError(t *testing.T) {
	in := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	bad := []string{
		"",
		"16x16",
		"16x16+0",
		"16X16+0+0",
		"16x16-0+0",
		"16x16+0-0",
		"-16x16+0+0",
		"+16x16+0+0",
		"16x16+0+0junk",
		"16x16+0+0 ",
		" 16x16+0+0",
		"16xx16+0+0",
		"axb+0+0",
		"16x16++0+0",
		"16x16+0+0+0",
		"16x16+0+",
		"x16+0+0",
		"16x+0+0",
		"99999999999999999999999x8+0+0",
		"8x8+99999999999999999999999+0",
		"8x8+0+99999999999999999999999",
		"8.5x8+0+0",
	}
	for _, crop := range bad {
		out, code, errStr := runCLI(t, []string{"tran", "--crop=" + crop, "-"}, in)
		if code != 1 {
			t.Fatalf("crop %q: code = %d, want 1 (stderr=%q)", crop, code, errStr)
		}
		if len(out) != 0 {
			t.Fatalf("crop %q: stdout must be empty on usage error", crop)
		}
	}
	// Malformed crop is a usage error even alongside --help, like
	// invalid --rotate/--flip values.
	out, code, _ := runCLI(t, []string{"tran", "--crop", "bogus", "--help"}, in)
	if code != 1 || len(out) != 0 {
		t.Fatalf("malformed crop with --help: code = %d, stdout = %d bytes, want 1 and empty", code, len(out))
	}
}

func TestTranCropZeroSizeWithHelpIsUsageError(t *testing.T) {
	for _, crop := range []string{"0x8+0+0", "8x0+0+0"} {
		out, code, errStr := runCLI(t, []string{"tran", "--crop", crop, "--help"}, nil)
		if code != 1 {
			t.Fatalf("crop %q with --help: code = %d, want 1 (stderr=%q)", crop, code, errStr)
		}
		if len(out) != 0 {
			t.Fatalf("crop %q with --help: stdout must be empty on usage error", crop)
		}
	}
}

func TestTranOverPixelCapIsErrorAndWritesNothing(t *testing.T) {
	in := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	// Patch the first SOF's dimensions to 20000x20000 (400 MP), well
	// over the 100 MP cap, leaving the rest of the file untouched.
	huge := append([]byte(nil), in...)
	patched := false
	for i := 2; i+9 < len(huge); {
		if huge[i] != 0xFF {
			t.Fatalf("expected marker at %d", i)
		}
		marker := huge[i+1]
		switch marker {
		case 0xDA:
			t.Fatal("reached SOS without patching SOF")
		case 0x01:
			i += 2
			continue
		}
		if marker >= 0xD0 && marker <= 0xD9 {
			i += 2
			continue
		}
		segLen := int(huge[i+2])<<8 | int(huge[i+3])
		if segLen < 2 {
			t.Fatalf("bad segment length %d at %d", segLen, i)
		}
		if marker == 0xC0 || marker == 0xC1 || marker == 0xC2 {
			// payload: precision, height(2), width(2), ...
			huge[i+5], huge[i+6] = 20000>>8, 20000&0xFF
			huge[i+7], huge[i+8] = 20000>>8, 20000&0xFF
			patched = true
		}
		if patched {
			break
		}
		i += 2 + segLen
	}
	if !patched {
		t.Fatal("no SOF segment found to patch")
	}
	if _, ok := jpegSOFInfo(huge); !ok {
		t.Fatal("patched fixture must still carry a parseable SOF")
	}

	dir := t.TempDir()
	outPath := filepath.Join(dir, "out.jpg")
	// Cap check runs before crop validation: even a misaligned crop
	// (which alone would be exit 1) must report the cap (exit 2).
	for _, args := range [][]string{
		{"tran", "--progressive", "-o", outPath, "-"},
		{"tran", "--crop", "12x8+0+0", "-o", outPath, "-"},
	} {
		_, code, errStr := runCLI(t, args, huge)
		if code != 2 {
			t.Fatalf("%v: code = %d, want 2 (stderr=%q)", args, code, errStr)
		}
		if !strings.Contains(errStr, "100 megapixel limit") {
			t.Fatalf("%v: stderr = %q, want the megapixel limit named", args, errStr)
		}
		if _, err := os.Lstat(outPath); !os.IsNotExist(err) {
			t.Fatalf("%v: over-cap input created output (stat err = %v)", args, err)
		}
	}
}

func TestTranCropWithoutSOFIsInvalidJPEG(t *testing.T) {
	in := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	truncated := in[:10] // SOI plus partial APP0: no parseable SOF
	if len(truncated) < 2 || truncated[0] != 0xFF || truncated[1] != 0xD8 {
		t.Fatal("fixture prefix must keep the SOI sniff passing")
	}
	// No parseable SOF means host crop validation is skipped and the
	// guest is where the input fails (exit 2, guest stderr). The
	// crop+rotate case is the two-pass path: its first guest pass
	// fails the same way.
	for _, args := range [][]string{
		{"tran", "--crop", "16x16+0+0", "-"},
		{"tran", "--crop", "16x16+0+0", "--rotate", "90", "-"},
	} {
		out, code, errStr := runCLI(t, args, truncated)
		if code != 2 {
			t.Fatalf("%v: code = %d, want 2 (stderr=%q)", args, code, errStr)
		}
		if len(out) != 0 {
			t.Fatal("stdout must be empty on invalid JPEG")
		}
		if !strings.Contains(errStr, "jpegtran exited with exit code 1") ||
			!strings.Contains(errStr, "Premature end of JPEG file") {
			t.Fatalf("%v: stderr = %q, want guest exit code and stderr", args, errStr)
		}
	}
}

func TestTranCropThenRotateFlipBothFlagOrders(t *testing.T) {
	in := encodeCropFixture(t, 48, 32, "--baseline", "--sample", "4:4:4")
	sw, _, src := decodePixels(t, in)

	cases := []struct {
		name   string
		crop   string
		cw, ch int
		x, y   int
		rest   []string
		rotate int
		flip   string
	}{
		{"crop then rotate 90", "24x8+8+16", 24, 8, 8, 16, []string{"--rotate", "90"}, 90, ""},
		{"crop then rotate 180", "16x16+16+8", 16, 16, 16, 8, []string{"--rotate", "180"}, 180, ""},
		{"crop then rotate 270", "8x24+16+0", 8, 24, 16, 0, []string{"--rotate", "270"}, 270, ""},
		{"crop then flip horizontal", "16x8+24+8", 16, 8, 24, 8, []string{"--flip", "horizontal"}, 0, "horizontal"},
		{"crop then flip vertical", "24x16+8+8", 24, 16, 8, 8, []string{"--flip", "vertical"}, 0, "vertical"},
		{"crop then rotate 90 flip horizontal", "24x16+8+8", 24, 16, 8, 8, []string{"--rotate", "90", "--flip", "horizontal"}, 90, "horizontal"},
		{"crop then rotate 180 flip vertical", "16x16+16+8", 16, 16, 16, 8, []string{"--rotate", "180", "--flip", "vertical"}, 180, "vertical"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sub := cropSubRect(src, sw, tc.x, tc.y, tc.cw, tc.ch)
			ew, eh, want := arrangeRotateThenFlip(tc.cw, tc.ch, sub, tc.rotate, tc.flip)
			// Reference: crop-first-then-transform as two separate
			// tran invocations. Combined output must match it
			// exactly, and the mathematical rearrangement within
			// IDCT-rounding tolerance (see assertCropPixelsWithin).
			seq1, code, errStr := runCLI(t, []string{"tran", "--crop", tc.crop, "-"}, in)
			if code != 0 {
				t.Fatalf("sequential crop: code = %d, stderr = %q", code, errStr)
			}
			seq2, code, errStr := runCLI(t, append([]string{"tran"}, append(tc.rest, "-")...), seq1)
			if code != 0 {
				t.Fatalf("sequential transform: code = %d, stderr = %q", code, errStr)
			}
			_, _, seqPix := decodePixels(t, seq2)
			orders := [][]string{
				append([]string{"tran", "--crop", tc.crop}, append(tc.rest, "-")...),
				append(append([]string{"tran"}, tc.rest...), "--crop", tc.crop, "-"),
			}
			var first []color.NRGBA
			for i, args := range orders {
				out, code, errStr := runCLI(t, args, in)
				if code != 0 {
					t.Fatalf("order %d %v: code = %d, stderr = %q", i, args, code, errStr)
				}
				_, _, got := decodePixels(t, out)
				assertCropPixels(t, out, ew, eh, seqPix)
				assertCropPixelsWithin(t, out, ew, eh, want, 4)
				if i == 0 {
					first = got
				} else if len(got) != len(first) {
					t.Fatalf("flag orders disagree on pixel count %d vs %d", len(got), len(first))
				} else {
					for j := range got {
						if got[j] != first[j] {
							t.Fatalf("flag orders disagree at pixel %d: %v vs %v", j, got[j], first[j])
						}
					}
				}
			}
		})
	}
}

func TestTranCropOrientationResetRules(t *testing.T) {
	base := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	payload := append([]byte("Exif\x00\x00"), exifTIFFWithWidth(6, false, 9999)...)
	in := make([]byte, 0, len(base)+64)
	in = append(in, base[:2]...)
	in = append(in, rawAppSegment(0xE1, payload)...)
	in = append(in, base[2:]...)

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"crop only leaves orientation 6", []string{"tran", "--crop", "16x16+16+16", "-"}, 6},
		{"crop+progressive leaves orientation 6", []string{"tran", "--crop", "16x16+16+16", "--progressive", "-"}, 6},
		{"crop+rotate resets orientation to 1", []string{"tran", "--crop", "16x16+16+16", "--rotate", "90", "-"}, 1},
		{"rotate before crop resets orientation to 1", []string{"tran", "--rotate", "90", "--crop", "16x16+16+16", "-"}, 1},
		{"crop+flip resets orientation to 1", []string{"tran", "--flip", "horizontal", "--crop", "16x16+16+16", "-"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code, errStr := runCLI(t, tc.args, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if got := jpegExifOrientation(out); got != tc.want {
				t.Fatalf("orientation = %d, want %d", got, tc.want)
			}
			if tc.want == 6 {
				if got := exifPayloadOf(t, out); !bytes.Equal(got, payload) {
					t.Fatalf("EXIF payload = % x, want untouched % x", got, payload)
				}
			}
		})
	}
}

func TestTranCropCombinesWithProgressiveAndStrip(t *testing.T) {
	in := encodeCropFixture(t, 32, 32, "--baseline", "--sample", "4:4:4")
	sw, _, src := decodePixels(t, in)
	want := cropSubRect(src, sw, 16, 8, 16, 16)

	out, code, errStr := runCLI(t, []string{"tran", "--crop", "16x16+16+8", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("crop+progressive: code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("crop+progressive: SOF marker = FF%02X, want FFC2", sof.marker)
	}
	assertCropPixels(t, out, 16, 16, want)

	withMedia := make([]byte, 0, len(in)+64)
	withMedia = append(withMedia, in[:2]...)
	withMedia = append(withMedia, rawAppSegment(0xE1, append([]byte("Exif\x00\x00"), []byte("STRIPTOKEN")...))...)
	withMedia = append(withMedia, rawAppSegment(0xFE, []byte("COMTOKEN"))...)
	withMedia = append(withMedia, in[2:]...)

	for name, args := range map[string][]string{
		"crop+strip":        {"tran", "--crop", "16x16+16+8", "--strip", "-"},
		"crop+rotate+strip": {"tran", "--crop", "16x16+16+8", "--rotate", "90", "--strip", "-"},
		"rotate+crop+strip": {"tran", "--rotate", "90", "--crop", "16x16+16+8", "--strip", "-"},
	} {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, args, withMedia)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if bytes.Contains(out, []byte("STRIPTOKEN")) || bytes.Contains(out, []byte("COMTOKEN")) {
				t.Fatal("strip output still carries source metadata")
			}
			if strings.Contains(name, "rotate") {
				ew, eh, rotated := arrangeRotateThenFlip(16, 16, want, 90, "")
				assertCropPixelsWithin(t, out, ew, eh, rotated, 4)
			} else {
				assertCropPixels(t, out, 16, 16, want)
			}
		})
	}
}

func TestTranHelpStatesCropBlockAlignedRestriction(t *testing.T) {
	out, code, _ := runCLI(t, []string{"tran", "--help"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	text := string(out)
	for _, want := range []string{"--crop", "block-aligned", "stored"} {
		if !strings.Contains(text, want) {
			t.Fatalf("tran help %q does not mention %q", text, want)
		}
	}
}

func FuzzParseCrop(f *testing.F) {
	for _, seed := range []string{
		"16x16+0+0",
		"8x24+16+8",
		"0x0+0+0",
		"016x016+00+00",
		"",
		"16x16",
		"16X16+0+0",
		"16x16-8+0",
		"99999999999999999999999x8+0+0",
		"8x8+0+0junk",
		"8x8++0+0",
		"2147483647x2147483647+2147483647+2147483647",
		"2147483648x8+0+0",
		"\x00\xffx+",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		rect, err := parseCrop(s)
		if err != nil {
			return
		}
		if rect.w < 0 || rect.h < 0 || rect.x < 0 || rect.y < 0 {
			t.Fatalf("parseCrop(%q) accepted negative field in %+v", s, rect)
		}
		again, err := parseCrop(fmt.Sprintf("%dx%d+%d+%d", rect.w, rect.h, rect.x, rect.y))
		if err != nil {
			t.Fatalf("parseCrop(%q) = %+v does not round-trip: %v", s, rect, err)
		}
		if again != rect {
			t.Fatalf("parseCrop(%q) = %+v, round-trip = %+v", s, rect, again)
		}
	})
}
