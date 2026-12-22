package main

import (
	"bytes"
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"
)

// quadrantJPEG encodes a 32x16 image through the real encode path
// (4:4:4, so an 8x8 MCU grid divides both dimensions) with one solid
// colour per quadrant: TL red, TR green, BL blue, BR yellow.
func quadrantJPEG(t *testing.T) []byte {
	t.Helper()
	const w, h = 32, 16
	quadrants := [4][3]byte{{220, 30, 30}, {30, 200, 30}, {30, 30, 220}, {220, 200, 30}}
	pix := make([]byte, 0, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			q := 0
			if x >= w/2 {
				q++
			}
			if y >= h/2 {
				q += 2
			}
			pix = append(pix, quadrants[q][0], quadrants[q][1], quadrants[q][2])
		}
	}
	out, code, errStr := runCLI(t, []string{"-", "--baseline", "--sample", "4:4:4", "-q", "95"}, ppmBinary("P6", w, h, pix))
	if code != 0 {
		t.Fatalf("encode quadrant fixture: code=%d stderr=%q", code, errStr)
	}
	return out
}

func decodePixels(t *testing.T, jpeg []byte) (w, h int, px []color.NRGBA) {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(jpeg))
	if err != nil {
		t.Fatalf("decode JPEG: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("format = %q, want jpeg", format)
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	px = make([]color.NRGBA, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			px[y*w+x] = color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
		}
	}
	return w, h, px
}

// arrangeRotateThenFlip maps already-decoded source pixels through
// the documented movement: rotate clockwise first, then flip
// (horizontal mirrors left-right, vertical mirrors top-bottom).
func arrangeRotateThenFlip(w, h int, src []color.NRGBA, rotate int, flip string) (int, int, []color.NRGBA) {
	dw, dh := w, h
	if rotate == 90 || rotate == 270 {
		dw, dh = h, w
	}
	dst := make([]color.NRGBA, dw*dh)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x, y
			switch rotate {
			case 90:
				dx, dy = h-1-y, x
			case 180:
				dx, dy = w-1-x, h-1-y
			case 270:
				dy = w - 1 - x
				dx = y
			}
			switch flip {
			case "horizontal":
				dx = dw - 1 - dx
			case "vertical":
				dy = dh - 1 - dy
			}
			dst[dy*dw+dx] = src[y*w+x]
		}
	}
	return dw, dh, dst
}

func TestTranRotateFlipArrangements(t *testing.T) {
	in := quadrantJPEG(t)
	sw, sh, src := decodePixels(t, in)
	type combo struct {
		name   string
		rotate int
		flip   string
	}
	var combos []combo
	for _, r := range []int{0, 90, 180, 270} {
		for _, f := range []string{"", "horizontal", "vertical"} {
			if r == 0 && f == "" {
				continue
			}
			combos = append(combos, combo{name: "rotate+flip", rotate: r, flip: f})
		}
	}
	for _, c := range combos {
		name := "single"
		args := []string{"tran"}
		if c.rotate != 0 {
			args = append(args, "--rotate", strconv.Itoa(c.rotate))
			name = "rotate"
		}
		if c.flip != "" {
			args = append(args, "--flip", c.flip)
			if c.rotate != 0 {
				name = "rotate+flip"
			} else {
				name = "flip"
			}
		}
		args = append(args, "-")
		t.Run(name+"/"+strconv.Itoa(c.rotate)+"/"+c.flip, func(t *testing.T) {
			out, code, errStr := runCLI(t, args, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			ew, eh, want := arrangeRotateThenFlip(sw, sh, src, c.rotate, c.flip)
			gw, gh, got := decodePixels(t, out)
			if gw != ew || gh != eh {
				t.Fatalf("dimensions = %dx%d, want %dx%d", gw, gh, ew, eh)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("pixel %d (x=%d,y=%d) = %v, want rearranged source %v", i, i%gw, i/gw, got[i], want[i])
				}
			}
		})
	}
}

func TestTranRotateFlipInvalidValuesAreUsageErrors(t *testing.T) {
	in := quadrantJPEG(t)
	for name, args := range map[string][]string{
		"rotate 45":       {"tran", "--rotate", "45", "-"},
		"rotate 0":        {"tran", "--rotate", "0", "-"},
		"rotate 360":      {"tran", "--rotate", "360", "-"},
		"rotate text":     {"tran", "--rotate", "abc", "-"},
		"flip diagonal":   {"tran", "--flip", "diagonal", "-"},
		"flip empty":      {"tran", "--flip=", "-"},
		"bad rotate help": {"tran", "--rotate", "45", "--help"},
		"bad flip help":   {"tran", "--flip", "sideways", "--help"},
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

func TestTranRotateCombinesWithProgressive(t *testing.T) {
	in := quadrantJPEG(t)
	out, code, errStr := runCLI(t, []string{"tran", "--rotate", "90", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	if w, h := decodeDims(t, out); w != 16 || h != 32 {
		t.Fatalf("dimensions = %dx%d, want 16x32 (swapped for 90 degrees)", w, h)
	}
}

func TestTranRotateCombinesWithStrip(t *testing.T) {
	in := quadrantJPEG(t)
	media := append([]byte("Exif\x00\x00"), []byte("STRIPTOKEN")...)
	withMedia := make([]byte, 0, len(in)+64)
	withMedia = append(withMedia, in[:2]...)
	withMedia = append(withMedia, rawAppSegment(0xE1, media)...)
	withMedia = append(withMedia, rawAppSegment(0xFE, []byte("COMTOKEN"))...)
	withMedia = append(withMedia, in[2:]...)

	sw, sh, src := decodePixels(t, in)
	out, code, errStr := runCLI(t, []string{"tran", "--rotate", "90", "--strip", "-"}, withMedia)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if bytes.Contains(out, []byte("STRIPTOKEN")) || bytes.Contains(out, []byte("COMTOKEN")) {
		t.Fatal("strip output still carries source metadata")
	}
	ew, eh, want := arrangeRotateThenFlip(sw, sh, src, 90, "")
	gw, gh, got := decodePixels(t, out)
	if gw != ew || gh != eh {
		t.Fatalf("dimensions = %dx%d, want %dx%d", gw, gh, ew, eh)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pixel %d = %v, want rearranged source %v", i, got[i], want[i])
		}
	}
}

func TestTranHelpStatesRotateFlipMovement(t *testing.T) {
	out, code, _ := runCLI(t, []string{"tran", "--help"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	text := string(out)
	for _, want := range []string{"--rotate", "clockwise", "--flip", "left-right", "top-bottom", "rotate", "then flipped"} {
		if !strings.Contains(text, want) {
			t.Fatalf("tran help %q does not mention %q", text, want)
		}
	}
}
