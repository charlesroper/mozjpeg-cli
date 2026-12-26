package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func encodePNGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG fixture: %v", err)
	}
	return buf.Bytes()
}

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func assertPixelNear(t *testing.T, got, want color.NRGBA, tol int) {
	t.Helper()
	for ch, gv := range map[string]int{"R": int(got.R), "G": int(got.G), "B": int(got.B)} {
		var wv int
		switch ch {
		case "R":
			wv = int(want.R)
		case "G":
			wv = int(want.G)
		case "B":
			wv = int(want.B)
		}
		if d := gv - wv; d < -tol || d > tol {
			t.Fatalf("channel %s = %d, want %d (±%d); pixel = %+v", ch, gv, wv, tol, got)
		}
	}
}

func centrePixel(t *testing.T, jpeg []byte) color.NRGBA {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(jpeg))
	if err != nil {
		t.Fatalf("decode output JPEG: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("output format = %q, want jpeg", format)
	}
	b := img.Bounds()
	return color.NRGBAModel.Convert(img.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)).(color.NRGBA)
}

func TestRunDecodesPNGFromStdin(t *testing.T) {
	in := encodePNGBytes(t, solidNRGBA(13, 7, color.NRGBA{20, 80, 160, 255}))
	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if errStr != "" {
		t.Fatalf("stderr = %q, want empty", errStr)
	}
	if w, h := decodeDims(t, out); w != 13 || h != 7 {
		t.Fatalf("dimensions = %dx%d, want 13x7", w, h)
	}
}

func TestRunFlattensAlphaOntoBackground(t *testing.T) {
	// Half-transparent red.
	in := encodePNGBytes(t, solidNRGBA(16, 16, color.NRGBA{255, 0, 0, 128}))
	cases := map[string]struct {
		args []string
		want color.NRGBA
	}{
		"default white": {nil, color.NRGBA{255, 127, 127, 255}},
		"black":         {[]string{"--background", "#000000"}, color.NRGBA{128, 0, 0, 255}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"-", "-q", "100", "--sample", "4:4:4"}, tc.args...)
			out, code, errStr := runCLI(t, args, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			got := centrePixel(t, out)
			for ch, gv := range map[string]int{"R": int(got.R), "G": int(got.G), "B": int(got.B)} {
				var wv int
				switch ch {
				case "R":
					wv = int(tc.want.R)
				case "G":
					wv = int(tc.want.G)
				case "B":
					wv = int(tc.want.B)
				}
				if d := gv - wv; d < -4 || d > 4 {
					t.Fatalf("channel %s = %d, want %d (±4); pixel = %+v", ch, gv, wv, got)
				}
			}
		})
	}

	// A solid semi-transparent palette entry flattens the same way:
	// half-transparent black on the default white gives mid-grey.
	t.Run("palette alpha on white", func(t *testing.T) {
		pal := image.NewPaletted(image.Rect(0, 0, 16, 16), color.Palette{
			color.NRGBA{0, 0, 0, 128},
		})
		out, code, errStr := runCLI(t, []string{"-", "-q", "100", "--sample", "4:4:4"}, encodePNGBytes(t, pal))
		if code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errStr)
		}
		assertPixelNear(t, centrePixel(t, out), color.NRGBA{127, 127, 127, 255}, 4)
	})
}

func TestRunRejectsInvalidBackground(t *testing.T) {
	in := encodePNGBytes(t, solidNRGBA(2, 2, color.NRGBA{1, 2, 3, 255}))
	cases := map[string][]string{
		"named colour":         {"-", "--background", "red"},
		"too short":            {"-", "--background", "#fff"},
		"five digits":          {"-", "--background", "#12345"},
		"non-hex":              {"-", "--background", "#gggggg"},
		"missing hash":         {"-", "--background", "123456"},
		"empty":                {"-", "--background="},
		"invalid with help":    {"--help", "--background", "bogus"},
		"invalid with version": {"--version", "--background", "#12"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			_, code, errStr := runCLI(t, args, in)
			if code != 1 {
				t.Fatalf("code = %d, want 1 (stderr=%q)", code, errStr)
			}
			if !strings.Contains(errStr, "--background") {
				t.Fatalf("stderr = %q, want it to name --background", errStr)
			}
		})
	}
	// Uppercase hex is valid.
	if _, code, errStr := runCLI(t, []string{"-", "--background", "#FF0000"}, in); code != 0 {
		t.Fatalf("uppercase hex: code = %d, stderr = %q", code, errStr)
	}
}

func TestRunDecodesPNGFormats(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 13, 7))
	for i := range gray.Pix {
		gray.Pix[i] = byte(40 + i*3)
	}
	palWithAlpha := image.NewPaletted(image.Rect(0, 0, 13, 7), color.Palette{
		color.NRGBA{200, 30, 10, 255},
		color.NRGBA{0, 0, 0, 128}, // semi-transparent palette entry
	})
	palOpaque := image.NewPaletted(image.Rect(0, 0, 13, 7), color.Palette{
		color.NRGBA{200, 30, 10, 255},
		color.NRGBA{10, 20, 30, 255},
	})
	for y := 0; y < 7; y++ {
		for x := 0; x < 13; x++ {
			palWithAlpha.SetColorIndex(x, y, uint8((x+y)%2))
			palOpaque.SetColorIndex(x, y, uint8((x+y)%2))
		}
	}
	cases := map[string]image.Image{
		"RGBA opaque":     solidNRGBA(13, 7, color.NRGBA{200, 30, 10, 255}),
		"RGBA":            solidNRGBA(13, 7, color.NRGBA{200, 30, 10, 128}),
		"grayscale":       gray,
		"palette":         palOpaque,
		"palette w alpha": palWithAlpha,
	}
	for name, img := range cases {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, []string{"-"}, encodePNGBytes(t, img))
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if w, h := decodeDims(t, out); w != 13 || h != 7 {
				t.Fatalf("dimensions = %dx%d, want 13x7", w, h)
			}
		})
	}
	t.Run("RGB colour type 2", func(t *testing.T) {
		out, code, errStr := runCLI(t, []string{"-"}, rgbPNGBytes(13, 7))
		if code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errStr)
		}
		if w, h := decodeDims(t, out); w != 13 || h != 7 {
			t.Fatalf("dimensions = %dx%d, want 13x7", w, h)
		}
	})

}

func TestRunReencodesJPEG(t *testing.T) {
	t.Run("RGB", func(t *testing.T) {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, solidNRGBA(16, 9, color.NRGBA{30, 120, 200, 255}), &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		out, code, errStr := runCLI(t, []string{"-"}, buf.Bytes())
		if code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errStr)
		}
		if w, h := decodeDims(t, out); w != 16 || h != 9 {
			t.Fatalf("dimensions = %dx%d, want 16x9", w, h)
		}
		if sof := parseSOF(t, out); sof.components != 3 {
			t.Fatalf("components = %d, want 3", sof.components)
		}
		// The same JPEG bytes in an extensionless file work alike.
		dir := t.TempDir()
		in := filepath.Join(dir, "input-noext")
		outPath := filepath.Join(dir, "out.jpg")
		if err := os.WriteFile(in, buf.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		if _, code, errStr := runCLI(t, []string{in, "-o", outPath}, nil); code != 0 {
			t.Fatalf("from file: code = %d, stderr = %q", code, errStr)
		}
	})
	t.Run("grayscale", func(t *testing.T) {
		gray := image.NewGray(image.Rect(0, 0, 11, 5))
		for i := range gray.Pix {
			gray.Pix[i] = 128
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, gray, &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		out, code, errStr := runCLI(t, []string{"-"}, buf.Bytes())
		if code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errStr)
		}
		if w, h := decodeDims(t, out); w != 11 || h != 5 {
			t.Fatalf("dimensions = %dx%d, want 11x5", w, h)
		}
		if sof := parseSOF(t, out); sof.components != 1 {
			t.Fatalf("components = %d, want 1 (grayscale preserved)", sof.components)
		}
	})
}

func TestRun16BitPNGWarning(t *testing.T) {
	// NRGBA64: 0xFF00 -> 254, 0x8080 -> 128, alpha opaque.
	img64 := image.NewNRGBA64(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img64.SetNRGBA64(x, y, color.NRGBA64{0xFF00, 0x8080, 0x0000, 0xFFFF})
		}
	}
	gray16 := image.NewGray16(image.Rect(0, 0, 16, 16))
	for i := range gray16.Pix {
		gray16.Pix[i] = 0x80 // value 0x8080 per pixel (big-endian bytes)
	}
	cases := map[string]struct {
		img  image.Image
		want color.NRGBA
	}{
		"NRGBA64": {img64, color.NRGBA{254, 128, 0, 255}},
		"Gray16":  {gray16, color.NRGBA{128, 128, 128, 255}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, []string{"-", "-q", "100", "--sample", "4:4:4"}, encodePNGBytes(t, tc.img))
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if !strings.Contains(errStr, "16-bit") || !strings.Contains(strings.ToLower(errStr), "warning") {
				t.Fatalf("stderr = %q, want a 16-bit warning", errStr)
			}
			if w, h := decodeDims(t, out); w != 16 || h != 16 {
				t.Fatalf("dimensions = %dx%d, want 16x16", w, h)
			}
			got := centrePixel(t, out)
			if d := int(got.R) - int(tc.want.R); d < -4 || d > 4 {
				t.Fatalf("R = %d, want %d (±4); pixel = %+v", got.R, tc.want.R, got)
			}
		})
	}
}

func writePNGChunk(buf *bytes.Buffer, typ string, data []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(data)))
	buf.WriteString(typ)
	buf.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte(typ))
	crc.Write(data)
	_ = binary.Write(buf, binary.BigEndian, crc.Sum32())
}

func pngSignatureBytes() []byte {
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
}

// pngHeaderBytes returns a PNG signature + IHDR + IEND with the given
// dimensions and no pixel data: enough for DecodeConfig, too little
// to decode, so only the 100 MP cap can reject it cleanly.
func pngHeaderBytes(w, h int) []byte {
	var buf bytes.Buffer
	buf.Write(pngSignatureBytes())
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // colour type: truecolour
	writePNGChunk(&buf, "IHDR", ihdr)
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

// rgbPNGBytes returns a solid truecolour (colour-type 2) PNG, which
// Go's png encoder never writes (it always emits colour-type 6).
func rgbPNGBytes(w, h int) []byte {
	var raw bytes.Buffer
	for y := 0; y < h; y++ {
		raw.WriteByte(0) // filter: none
		for x := 0; x < w; x++ {
			raw.Write([]byte{200, 30, 10})
		}
	}
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	_, _ = zw.Write(raw.Bytes())
	zw.Close()

	var buf bytes.Buffer
	buf.Write(pngSignatureBytes())
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // colour type: truecolour
	writePNGChunk(&buf, "IHDR", ihdr)
	writePNGChunk(&buf, "IDAT", compressed.Bytes())
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

// jpegHeaderBytes returns SOI + SOF0 + SOS header for the given
// dimensions with no scan data: enough for DecodeConfig.
func jpegHeaderBytes(w, h, ncomp int) []byte {
	b := []byte{0xFF, 0xD8}
	segLen := 8 + 3*ncomp
	b = append(b, 0xFF, 0xC0, byte(segLen>>8), byte(segLen), 8,
		byte(h>>8), byte(h), byte(w>>8), byte(w), byte(ncomp))
	for i := 0; i < ncomp; i++ {
		b = append(b, byte(i+1), 0x11, 0)
	}
	sosLen := 6 + 2*ncomp
	b = append(b, 0xFF, 0xDA, byte(sosLen>>8), byte(sosLen), byte(ncomp))
	for i := 0; i < ncomp; i++ {
		b = append(b, byte(i+1), 0)
	}
	return append(b, 0, 63, 0, 0xFF, 0xD9)
}

func TestRunRejectsOver100MP(t *testing.T) {
	cases := map[string][]byte{
		"PNG":  pngHeaderBytes(10001, 10000),
		"JPEG": jpegHeaderBytes(10001, 10000, 3),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, []string{"-"}, in)
			if code != 2 {
				t.Fatalf("code = %d, want 2 (stderr=%q)", code, errStr)
			}
			if len(out) != 0 {
				t.Fatal("stdout must be empty on failure")
			}
			if !strings.Contains(errStr, "100") {
				t.Fatalf("stderr = %q, want mention of the 100 megapixel limit", errStr)
			}
		})
	}
}

func TestRunRejectsCMYKJPEG(t *testing.T) {
	// 8x8 red CMYK JPEG (testdata/cmyk.jpg, generated with
	// ImageMagick: convert -size 8x8 xc:red -colorspace CMYK).
	in, err := os.ReadFile(filepath.Join("testdata", "cmyk.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 2 {
		t.Fatalf("code = %d, want 2 (stderr=%q)", code, errStr)
	}
	if len(out) != 0 {
		t.Fatal("stdout must be empty on failure")
	}
	if !strings.Contains(errStr, "CMYK") {
		t.Fatalf("stderr = %q, want CMYK explained", errStr)
	}
}

func TestRunRejectsUnsupportedFormats(t *testing.T) {
	bmp := append([]byte("BM"), make([]byte, 52)...)
	webp := append([]byte("RIFF"), 0, 0, 0, 0)
	webp = append(webp, []byte("WEBPVP8 ")...)
	avif := append([]byte{0, 0, 0, 24}, []byte("ftypavif")...)
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic")...)
	tiff := append([]byte("II"), 42, 0, 8, 0, 0, 0)
	cases := map[string][]byte{
		"BMP":   bmp,
		"WebP":  webp,
		"AVIF":  avif,
		"HEIC":  heic,
		"TIFF":  tiff,
		"text":  []byte("hello world, not an image"),
		"empty": {},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, []string{"-"}, in)
			if code != 2 {
				t.Fatalf("code = %d, want 2 (stderr=%q)", code, errStr)
			}
			if len(out) != 0 {
				t.Fatal("stdout must be empty on failure")
			}
			for _, want := range []string{"PNG", "JPEG", "PPM", "PGM"} {
				if !strings.Contains(errStr, want) {
					t.Fatalf("stderr = %q, want it to name supported format %s", errStr, want)
				}
			}
		})
	}
}

func TestRunPNGFileRegardlessOfExtension(t *testing.T) {
	dir := t.TempDir()
	// PNG bytes in a file with a misleading extension and in an
	// extensionless file must both work: format comes from bytes.
	for _, name := range []string{"photo.jpg", "input-noext"} {
		t.Run(name, func(t *testing.T) {
			in := filepath.Join(dir, name)
			out := filepath.Join(dir, name+".out.jpg")
			if err := os.WriteFile(in, encodePNGBytes(t, solidNRGBA(5, 3, color.NRGBA{9, 9, 9, 255})), 0644); err != nil {
				t.Fatal(err)
			}
			_, code, errStr := runCLI(t, []string{in, "-o", out}, nil)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if w, h := decodeDims(t, data); w != 5 || h != 3 {
				t.Fatalf("dimensions = %dx%d, want 5x3", w, h)
			}
		})
	}
}

func flattenToPNMReference(img image.Image, bg [3]byte) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	_, isGray := img.(*image.Gray)
	_, isGray16 := img.(*image.Gray16)
	grayOnly := isGray || isGray16
	channels, magic := 3, "P6"
	if grayOnly {
		channels, magic = 1, "P5"
	}
	header := fmt.Sprintf("%s\n%d %d\n255\n", magic, w, h)
	var buf bytes.Buffer
	buf.Grow(len(header) + w*h*channels)
	buf.WriteString(header)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64)
			a := uint32(c.A)
			if grayOnly {
				buf.WriteByte(flattenChannel(c.R, a, uint32(bg[0])))
			} else {
				buf.WriteByte(flattenChannel(c.R, a, uint32(bg[0])))
				buf.WriteByte(flattenChannel(c.G, a, uint32(bg[1])))
				buf.WriteByte(flattenChannel(c.B, a, uint32(bg[2])))
			}
		}
	}
	return buf.Bytes()
}

func TestFlattenToPNMMatchesReference(t *testing.T) {
	bg := [3]byte{0x12, 0x80, 0xef}

	nrgba := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	rgba := image.NewRGBA(image.Rect(0, 0, 16, 16))
	gray := image.NewGray(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			a := uint8((y*16 + x))
			r := uint8((x * 17) & 0xff)
			g := uint8((y * 19) & 0xff)
			b := uint8(((x + y) * 13) & 0xff)
			nrgba.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
			// Premultiply for valid RGBA.
			pr := uint8(uint16(r) * uint16(a) / 255)
			pg := uint8(uint16(g) * uint16(a) / 255)
			pb := uint8(uint16(b) * uint16(a) / 255)
			rgba.SetRGBA(x, y, color.RGBA{R: pr, G: pg, B: pb, A: a})
			gray.SetGray(x, y, color.Gray{Y: a})
		}
	}

	pal := color.Palette{
		color.NRGBA{R: 0, G: 0, B: 0, A: 0},
		color.NRGBA{R: 255, G: 10, B: 20, A: 128},
		color.NRGBA{R: 30, G: 200, B: 90, A: 255},
	}
	palImg := image.NewPaletted(image.Rect(0, 0, 9, 7), pal)
	for y := 0; y < 7; y++ {
		for x := 0; x < 9; x++ {
			palImg.SetColorIndex(x, y, uint8((x+y)%len(pal)))
		}
	}

	makeYCbCr := func(rect image.Rectangle, sr image.YCbCrSubsampleRatio) *image.YCbCr {
		img := image.NewYCbCr(rect, sr)
		for i := range img.Y {
			img.Y[i] = byte((i*37 + 11) & 0xff)
		}
		for i := range img.Cb {
			img.Cb[i] = byte((i*53 + 29) & 0xff)
			img.Cr[i] = byte((i*71 + 43) & 0xff)
		}
		return img
	}

	cases := map[string]image.Image{
		"NRGBA":         nrgba,
		"NRGBA-sub":     nrgba.SubImage(image.Rect(3, 5, 13, 14)),
		"RGBA":          rgba,
		"RGBA-sub":      rgba.SubImage(image.Rect(2, 3, 11, 15)),
		"Gray":          gray,
		"Gray-sub":      gray.SubImage(image.Rect(1, 2, 10, 12)),
		"Paletted":      palImg,
		"YCbCr-420":     makeYCbCr(image.Rect(0, 0, 15, 13), image.YCbCrSubsampleRatio420),
		"YCbCr-422":     makeYCbCr(image.Rect(0, 0, 15, 13), image.YCbCrSubsampleRatio422),
		"YCbCr-444":     makeYCbCr(image.Rect(0, 0, 15, 13), image.YCbCrSubsampleRatio444),
		"YCbCr-440":     makeYCbCr(image.Rect(0, 0, 15, 13), image.YCbCrSubsampleRatio440),
		"YCbCr-420-sub": makeYCbCr(image.Rect(3, 5, 16, 17), image.YCbCrSubsampleRatio420),
	}
	for name, img := range cases {
		t.Run(name, func(t *testing.T) {
			got := flattenToPNM(img, bg)
			want := flattenToPNMReference(img, bg)
			if !bytes.Equal(got, want) {
				t.Fatalf("flattenToPNM(%s) differs from reference (got %d bytes, want %d bytes)", name, len(got), len(want))
			}
		})
	}
}
