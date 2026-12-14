package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// appSeg builds a raw JPEG APP segment (marker without 0xFF prefix
// handling: marker is the second byte, e.g. 0xE1 for APP1).
func rawAppSegment(marker byte, payload []byte) []byte {
	seg := []byte{0xFF, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(seg, payload...)
}

type appPayload struct {
	marker  byte
	payload []byte
}

// outputAppSegments extracts APP segments (in order) from a JPEG
// using a test-side marker walk, stopping at SOS.
func outputAppSegments(t *testing.T, data []byte) []appPayload {
	t.Helper()
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Fatalf("not a JPEG: % x", data[:min(4, len(data))])
	}
	var out []appPayload
	for i := 2; i+1 < len(data); {
		if data[i] != 0xFF {
			t.Fatalf("expected marker at %d, got % x", i, data[i:i+2])
		}
		marker := data[i+1]
		for marker == 0xFF {
			i++
			if i+1 >= len(data) {
				t.Fatal("truncated marker")
			}
			marker = data[i+1]
		}
		switch {
		case marker == 0xDA:
			return out
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD9):
			i += 2
			continue
		}
		if i+3 >= len(data) {
			t.Fatal("truncated segment header")
		}
		segLen := int(data[i+2])<<8 | int(data[i+3])
		if segLen < 2 || i+2+segLen > len(data) {
			t.Fatalf("bad segment length %d at %d", segLen, i)
		}
		if marker >= 0xE0 && marker <= 0xEF {
			out = append(out, appPayload{marker, data[i+4 : i+2+segLen]})
		}
		i += 2 + segLen
	}
	return out
}

func payloadsForMarker(segs []appPayload, marker byte) [][]byte {
	var out [][]byte
	for _, s := range segs {
		if s.marker == marker {
			out = append(out, s.payload)
		}
	}
	return out
}

// jpegWithAppSegments encodes img as JPEG and inserts the given raw
// APP segments immediately after SOI, in order.
func jpegWithAppSegments(t *testing.T, img image.Image, segs ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	out := make([]byte, 0, len(data)+64)
	out = append(out, data[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, data[2:]...)
}

func TestRunPreservesJPEGAppSegments(t *testing.T) {
	img := solidNRGBA(16, 16, color.NRGBA{30, 120, 200, 255})
	exif := append([]byte("Exif\x00\x00"), []byte("EXIFUNIQUE")...)
	xmp := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), []byte("XMPUNIQUE")...)
	icc := append([]byte("ICC_PROFILE\x00\x01\x01"), []byte("ICCUNIQUE")...)
	iptc := []byte("Photoshop IRB IPTCUNIQUE")
	// Source APP0/APP14 payloads must not be copied: cjpeg writes
	// its own JFIF APP0, and a copied APP14 could corrupt colours.
	app0 := rawAppSegment(0xE0, append([]byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), []byte("APP0UNIQUE")...))
	app14 := rawAppSegment(0xEE, append([]byte("Adobe\x00\x64\x00\x00\x00\x00\x00"), []byte("APP14UNIQUE")...))

	in := jpegWithAppSegments(t, img,
		app0,
		rawAppSegment(0xE1, exif),
		rawAppSegment(0xE2, icc),
		rawAppSegment(0xE1, xmp),
		rawAppSegment(0xED, iptc),
		app14,
	)

	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	segs := outputAppSegments(t, out)

	app1 := payloadsForMarker(segs, 0xE1)
	if len(app1) != 2 || !bytes.Equal(app1[0], exif) || !bytes.Equal(app1[1], xmp) {
		t.Fatalf("APP1 payloads = %q, want EXIF then XMP preserved", app1)
	}
	if got := payloadsForMarker(segs, 0xE2); len(got) != 1 || !bytes.Equal(got[0], icc) {
		t.Fatalf("APP2 payloads = %q, want ICC preserved", got)
	}
	if got := payloadsForMarker(segs, 0xED); len(got) != 1 || !bytes.Equal(got[0], iptc) {
		t.Fatalf("APP13 payloads = %q, want IPTC preserved", got)
	}
	for _, leak := range []string{"APP0UNIQUE", "APP14UNIQUE"} {
		if bytes.Contains(out, []byte(leak)) {
			t.Fatalf("output contains excluded source payload %s", leak)
		}
	}
	if got := payloadsForMarker(segs, 0xEE); len(got) != 0 {
		t.Fatalf("APP14 segments in output = %q, want none", got)
	}
}

// pngChunkSpec is one extra PNG chunk for pngWithChunks.
type pngChunkSpec struct {
	typ  string
	data []byte
}

// pngWithChunks builds a truecolour PNG of the given pixel function,
// with extra chunks inserted after IHDR and before IDAT.
func pngWithChunks(t *testing.T, w, h int, pixel func(x, y int) (byte, byte, byte), extra []pngChunkSpec) []byte {
	t.Helper()
	var raw bytes.Buffer
	for y := 0; y < h; y++ {
		raw.WriteByte(0)
		for x := 0; x < w; x++ {
			r, g, b := pixel(x, y)
			raw.Write([]byte{r, g, b})
		}
	}
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write(pngSignatureBytes())
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8
	ihdr[9] = 2
	writePNGChunk(&buf, "IHDR", ihdr)
	for _, c := range extra {
		writePNGChunk(&buf, c.typ, c.data)
	}
	writePNGChunk(&buf, "IDAT", compressed.Bytes())
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

func iccpChunkData(profile []byte) []byte {
	return append([]byte("test-profile\x00\x00"), zlibData(profile)...)
}

// zlibData compresses data; writes to a bytes.Buffer cannot fail.
func zlibData(data []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

// exifTIFF builds a minimal TIFF header + IFD0 holding a single
// SHORT orientation (0x0112) entry, in the requested byte order.
func exifTIFF(orientation uint16, bigEndian bool) []byte {
	var bo binary.ByteOrder = binary.LittleEndian
	tag := "II"
	if bigEndian {
		bo, tag = binary.BigEndian, "MM"
	}
	tiff := make([]byte, 8+2+12+4)
	copy(tiff, tag)
	bo.PutUint16(tiff[2:4], 42)
	bo.PutUint32(tiff[4:8], 8)
	bo.PutUint16(tiff[8:10], 1)
	bo.PutUint16(tiff[10:12], 0x0112)
	bo.PutUint16(tiff[12:14], 3) // SHORT
	bo.PutUint32(tiff[14:18], 1)
	bo.PutUint16(tiff[18:20], orientation)
	return tiff
}

func pixelAt(t *testing.T, jpegData []byte, x, y int) color.NRGBA {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(jpegData))
	if err != nil {
		t.Fatalf("decode output JPEG: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("output format = %q, want jpeg", format)
	}
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func TestRunPreservesPNGICCCAndEXIF(t *testing.T) {
	profile := []byte("FAKEICCPROFILE")
	tiff := exifTIFF(1, false)
	in := pngWithChunks(t, 16, 16, func(x, y int) (byte, byte, byte) {
		return 30, 120, 200
	}, []pngChunkSpec{
		{"iCCP", iccpChunkData(profile)},
		{"eXIf", tiff},
	})

	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if errStr != "" {
		t.Fatalf("stderr = %q, want empty", errStr)
	}
	segs := outputAppSegments(t, out)
	wantICC := append([]byte("ICC_PROFILE\x00\x01\x01"), profile...)
	if got := payloadsForMarker(segs, 0xE2); len(got) != 1 || !bytes.Equal(got[0], wantICC) {
		t.Fatalf("APP2 payloads = %q, want %q", got, wantICC)
	}
	wantEXIF := append([]byte("Exif\x00\x00"), tiff...)
	if got := payloadsForMarker(segs, 0xE1); len(got) != 1 || !bytes.Equal(got[0], wantEXIF) {
		t.Fatalf("APP1 payloads = %q, want %q", got, wantEXIF)
	}
}

func TestRunSplitsLargePNGICCProfile(t *testing.T) {
	profile := make([]byte, 70000)
	for i := range profile {
		profile[i] = byte(i % 251)
	}
	in := pngWithChunks(t, 16, 16, func(x, y int) (byte, byte, byte) {
		return 30, 120, 200
	}, []pngChunkSpec{{"iCCP", iccpChunkData(profile)}})

	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	segs := payloadsForMarker(outputAppSegments(t, out), 0xE2)
	if len(segs) != 2 {
		t.Fatalf("APP2 segments = %d, want 2 for a 70000-byte profile", len(segs))
	}
	var reassembled []byte
	for i, seg := range segs {
		header := "ICC_PROFILE\x00"
		if !bytes.HasPrefix(seg, []byte(header)) {
			t.Fatalf("segment %d: missing ICC_PROFILE header: %q", i, seg[:min(16, len(seg))])
		}
		if seg[len(header)] != byte(i+1) || seg[len(header)+1] != 2 {
			t.Fatalf("segment %d: chunk seq/total = %d/%d, want %d/2",
				i, seg[len(header)], seg[len(header)+1], i+1)
		}
		if len(seg) > 65533 {
			t.Fatalf("segment %d payload = %d bytes, want <= 65533", i, len(seg))
		}
		reassembled = append(reassembled, seg[len(header)+2:]...)
	}
	if !bytes.Equal(reassembled, profile) {
		t.Fatalf("reassembled profile (%d bytes) differs from the %d-byte source profile",
			len(reassembled), len(profile))
	}
}

func TestRunWarnsOnUncarriablePNGChunks(t *testing.T) {
	in := pngWithChunks(t, 16, 16, func(x, y int) (byte, byte, byte) {
		return 30, 120, 200
	}, []pngChunkSpec{
		{"tEXt", []byte("Comment\x00a private note")},
		{"zTXt", append([]byte("Description\x00\x00"), zlibData([]byte("compressed text"))...)},
		{"pHYs", []byte{0, 0, 0x0B, 0x13, 0, 0, 2, 0xEE, 0x00}},
		{"gAMA", []byte{0x00, 0x00, 0xB1, 0x8F}},
		{"iCCP", iccpChunkData([]byte("FIRSTPROFILE"))},
		{"iCCP", iccpChunkData([]byte("SECONDPROFILE"))},
	})

	out, code, errStr := runCLI(t, []string{"-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if len(out) == 0 {
		t.Fatal("no output JPEG")
	}
	for _, chunk := range []string{"tEXt", "zTXt", "pHYs", "gAMA", "iCCP"} {
		if !bytes.Contains([]byte(errStr), []byte(chunk)) {
			t.Fatalf("stderr = %q, want a warning naming dropped %s chunk", errStr, chunk)
		}
	}
	if bytes.Contains(out, []byte("a private note")) {
		t.Fatal("output contains text that cannot be carried into JPEG")
	}
	// Warnings are not suppressed by --strip.
	if _, code, errStr := runCLI(t, []string{"-", "--strip"}, in); code != 0 {
		t.Fatalf("strip: code = %d, stderr = %q", code, errStr)
	} else if !bytes.Contains([]byte(errStr), []byte("tEXt")) {
		t.Fatalf("strip: stderr = %q, want tEXt warning retained", errStr)
	}
}

// TestScanJPEGSegmentsBetweenScans checks that APP segments after
// a progressive JPEG scan (with FF00 stuffing and an RST marker in
// the entropy data) are still found.
func TestScanJPEGSegmentsBetweenScans(t *testing.T) {
	app1 := rawAppSegment(0xE1, []byte("Exif\x00\x00XX"))
	app2 := rawAppSegment(0xE2, []byte("ICC_PROFILE\x00\x01\x01YY"))
	sos := []byte{0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00}
	entropy := []byte{0x11, 0x22, 0xFF, 0x00, 0x33, 0xFF, 0xD0, 0x44}
	data := []byte{0xFF, 0xD8}
	data = append(data, app1...)
	data = append(data, sos...)
	data = append(data, entropy...)
	data = append(data, app2...)
	data = append(data, sos...)
	data = append(data, 0x99, 0xFF, 0xD9)

	got := jpegAppSegments(data)
	if len(got) != 2 || !bytes.Equal(got[0], app1) || !bytes.Equal(got[1], app2) {
		t.Fatalf("jpegAppSegments = % x, want APP1 then APP2 across scans", got)
	}
}

// halvesImage is a 32x16 image: left half red, right half blue.
func halvesImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 16 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func assertRedAt(t *testing.T, jpegData []byte, x, y int) {
	t.Helper()
	p := pixelAt(t, jpegData, x, y)
	if int(p.R)-int(p.B) < 100 {
		t.Fatalf("pixel (%d,%d) = %+v, want predominantly red", x, y, p)
	}
}

func assertBlueAt(t *testing.T, jpegData []byte, x, y int) {
	t.Helper()
	p := pixelAt(t, jpegData, x, y)
	if int(p.B)-int(p.R) < 100 {
		t.Fatalf("pixel (%d,%d) = %+v, want predominantly blue", x, y, p)
	}
}

func assertNoMetadata(t *testing.T, jpegData []byte) {
	t.Helper()
	for _, seg := range outputAppSegments(t, jpegData) {
		if seg.marker == 0xE1 || seg.marker == 0xE2 || seg.marker == 0xED {
			t.Fatalf("output contains APP segment marker %#x after --strip", seg.marker)
		}
	}
}

func TestRunStripBakesJPEGOrientation(t *testing.T) {
	exifPayload := append([]byte("Exif\x00\x00"), exifTIFF(6, false)...)
	icc := append([]byte("ICC_PROFILE\x00\x01\x01"), []byte("ICCUNIQUE")...)
	in := jpegWithAppSegments(t, halvesImage(),
		rawAppSegment(0xE1, exifPayload),
		rawAppSegment(0xE2, icc),
	)
	args := []string{"-", "-q", "100", "--sample", "4:4:4"}

	// Default: orientation preserved as metadata, pixels untouched.
	out, code, errStr := runCLI(t, args, in)
	if code != 0 {
		t.Fatalf("default: code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 32 || h != 16 {
		t.Fatalf("default: dimensions = %dx%d, want 32x16 (orientation not baked)", w, h)
	}
	if !bytes.Contains(out, exifPayload) {
		t.Fatal("default: EXIF APP1 not preserved")
	}
	assertRedAt(t, out, 8, 8)
	assertBlueAt(t, out, 24, 8)

	// --strip: metadata gone, orientation 6 (rotate 90 CW) baked:
	// 32x16 becomes 16x32, stored left (red) becomes top.
	out, code, errStr = runCLI(t, append(args, "--strip"), in)
	if code != 0 {
		t.Fatalf("strip: code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 16 || h != 32 {
		t.Fatalf("strip: dimensions = %dx%d, want 16x32 (orientation 6 baked)", w, h)
	}
	assertNoMetadata(t, out)
	assertRedAt(t, out, 8, 8)
	assertBlueAt(t, out, 8, 24)
}

func TestRunStripBakesPNGEXIFOrientationBigEndian(t *testing.T) {
	tiff := exifTIFF(6, true)
	in := pngWithChunks(t, 32, 16, func(x, y int) (byte, byte, byte) {
		if x < 16 {
			return 255, 0, 0
		}
		return 0, 0, 255
	}, []pngChunkSpec{
		{"eXIf", tiff},
		{"iCCP", iccpChunkData([]byte("FAKEICC"))},
	})
	args := []string{"-", "-q", "100", "--sample", "4:4:4"}

	// Default: eXIf becomes APP1, iCCP becomes APP2, no rotation.
	out, code, errStr := runCLI(t, args, in)
	if code != 0 {
		t.Fatalf("default: code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 32 || h != 16 {
		t.Fatalf("default: dimensions = %dx%d, want 32x16", w, h)
	}
	if !bytes.Contains(out, append([]byte("Exif\x00\x00"), tiff...)) {
		t.Fatal("default: eXIf not preserved as APP1")
	}

	// --strip: big-endian orientation 6 baked, ICC and EXIF gone.
	out, code, errStr = runCLI(t, append(args, "--strip"), in)
	if code != 0 {
		t.Fatalf("strip: code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 16 || h != 32 {
		t.Fatalf("strip: dimensions = %dx%d, want 16x32 (orientation 6 baked)", w, h)
	}
	assertNoMetadata(t, out)
	assertRedAt(t, out, 8, 8)
	assertBlueAt(t, out, 8, 24)
}

func FuzzScanJPEGSegments(f *testing.F) {
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x08, 'E', 'x', 'i', 'f', 0x00, 0x00, 0xFF, 0xDA})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x02, 0xFF, 0xD9})
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xD8, 0xFF})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xFF, 0xFF, 0xE2, 0xFF, 0xFF})
	// Progressive: APP1, SOS + entropy (stuffing, RST0), APP2, SOS, EOI.
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x04, 'X', 'X',
		0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00,
		0x11, 0xFF, 0x00, 0xFF, 0xD0, 0x22,
		0xFF, 0xE2, 0x00, 0x04, 'Y', 'Y',
		0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00, 0x99, 0xFF, 0xD9})
	f.Add([]byte("not a jpeg"))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, seg := range scanJPEGSegments(data) {
			if len(seg.raw) != len(seg.payload)+4 {
				t.Fatalf("raw len %d, payload len %d", len(seg.raw), len(seg.payload))
			}
			if seg.raw[0] != 0xFF || seg.raw[1] != seg.marker {
				t.Fatalf("raw segment header % x, marker %#x", seg.raw[:2], seg.marker)
			}
			if got := int(seg.raw[2])<<8 | int(seg.raw[3]); got != len(seg.payload)+2 {
				t.Fatalf("segment length field %d, payload+2 = %d", got, len(seg.payload)+2)
			}
			if !bytes.Equal(seg.raw[4:], seg.payload) {
				t.Fatal("payload is not the raw segment body")
			}
		}
		for _, raw := range jpegAppSegments(data) {
			switch raw[1] {
			case 0xE1, 0xE2, 0xED:
			default:
				t.Fatalf("jpegAppSegments returned marker %#x", raw[1])
			}
			if len(raw) < 4 || len(raw) > 65537 {
				t.Fatalf("raw APP segment length %d out of range", len(raw))
			}
		}
		if o := jpegExifOrientation(data); o < 1 || o > 8 {
			t.Fatalf("orientation %d out of range", o)
		}
	})
}

func FuzzParsePNGMetadata(f *testing.F) {
	var seed bytes.Buffer
	seed.Write(pngSignatureBytes())
	writePNGChunk(&seed, "IHDR", make([]byte, 13))
	writePNGChunk(&seed, "tEXt", []byte("Comment\x00hello"))
	writePNGChunk(&seed, "iCCP", append([]byte("name\x00\x00"), zlibData([]byte("profile"))...))
	writePNGChunk(&seed, "eXIf", exifTIFF(6, false))
	writePNGChunk(&seed, "IEND", nil)
	f.Add(seed.Bytes())
	f.Add(pngSignatureBytes())
	f.Add([]byte{})
	f.Add(append(pngSignatureBytes(), 0xFF, 0xFF, 0xFF, 0xFF, 'i', 'C', 'C', 'P'))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, chunk := range scanPNGChunks(data) {
			_ = chunk
		}
		meta := parsePNGMetadata(data)
		if meta.exif != nil && len(meta.exif)+len("Exif\x00\x00") > maxSegmentPayload {
			t.Fatalf("exif of %d bytes exceeds one APP1 segment", len(meta.exif))
		}
		if len(meta.icc) > maxICCProfileBytes {
			t.Fatalf("ICC profile of %d bytes exceeds cap %d", len(meta.icc), maxICCProfileBytes)
		}
		// Generated ICC segments must reassemble to the profile
		// and each fit in one APP2 segment.
		var reassembled []byte
		for _, seg := range iccAppSegments(meta.icc) {
			payload := seg[4:]
			if len(payload) > maxSegmentPayload {
				t.Fatalf("APP2 payload %d bytes exceeds segment cap", len(payload))
			}
			reassembled = append(reassembled, payload[iccSegmentHeaderLen:]...)
		}
		if !bytes.Equal(reassembled, meta.icc) {
			t.Fatalf("ICC segments reassemble to %d bytes, profile is %d", len(reassembled), len(meta.icc))
		}
		if seg := exifAppSegment(meta.exif); meta.exif != nil && seg == nil {
			t.Fatal("exif that fits returned a nil segment")
		}
	})
}

func FuzzEXIFOrientation(f *testing.F) {
	f.Add(exifTIFF(6, false))
	f.Add(exifTIFF(3, true))
	f.Add(exifTIFF(1, false))
	f.Add([]byte{})
	f.Add([]byte("II*\x00\x08\x00\x00\x00"))
	f.Add([]byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03"))
	f.Fuzz(func(t *testing.T, tiff []byte) {
		if o := exifOrientation(tiff); o < 1 || o > 8 {
			t.Fatalf("orientation %d out of range for % x", o, tiff)
		}
	})
}

// TestRunStripBakesAllOrientations puts a red block in the stored
// top-left corner of a 32x16 image and checks where it lands (and
// the output dimensions) for every EXIF orientation 1..8 under
// --strip. Expected positions follow the EXIF orientation
// definitions: 2 mirrors horizontally, 5 transposes, 6 rotates
// 90 CW, 7 transposes anti-diagonally, 8 rotates 90 CCW, etc.
func TestRunStripBakesAllOrientations(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	cases := []struct {
		orientation  uint16
		wantW, wantH int
		cx, cy       int // expected centre of the red block
		notX, notY   int // a point that must not be red
	}{
		{1, 32, 16, 4, 4, 28, 12},
		{2, 32, 16, 28, 4, 4, 12},
		{3, 32, 16, 28, 12, 4, 4},
		{4, 32, 16, 4, 12, 28, 4},
		{5, 16, 32, 4, 4, 12, 28},
		{6, 16, 32, 12, 4, 4, 28},
		{7, 16, 32, 12, 28, 4, 4},
		{8, 16, 32, 4, 28, 12, 4},
	}
	for _, tc := range cases {
		t.Run(string(rune('0'+tc.orientation)), func(t *testing.T) {
			exifPayload := append([]byte("Exif\x00\x00"), exifTIFF(tc.orientation, false)...)
			in := jpegWithAppSegments(t, img, rawAppSegment(0xE1, exifPayload))
			out, code, errStr := runCLI(t, []string{"-", "-q", "100", "--sample", "4:4:4", "--strip"}, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if w, h := decodeDims(t, out); w != tc.wantW || h != tc.wantH {
				t.Fatalf("dimensions = %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
			assertRedAt(t, out, tc.cx, tc.cy)
			p := pixelAt(t, out, tc.notX, tc.notY)
			if int(p.R)-int(p.B) >= 100 {
				t.Fatalf("pixel (%d,%d) = %+v, want not-red", tc.notX, tc.notY, p)
			}
		})
	}
}

func TestRunStripTreatsMalformedOrientationAs1(t *testing.T) {
	cases := map[string][]byte{
		"garbage TIFF":     append([]byte("Exif\x00\x00"), []byte("not a TIFF at all, honestly")...),
		"out of range 9":   append([]byte("Exif\x00\x00"), exifTIFF(9, false)...),
		"zero":             append([]byte("Exif\x00\x00"), exifTIFF(0, true)...),
		"truncated header": append([]byte("Exif\x00\x00"), []byte("II*\x00")...),
		"missing EXIF":     nil,
		"orientation 1":    append([]byte("Exif\x00\x00"), exifTIFF(1, false)...),
	}
	for name, exifPayload := range cases {
		t.Run(name, func(t *testing.T) {
			var in []byte
			if exifPayload != nil {
				in = jpegWithAppSegments(t, halvesImage(), rawAppSegment(0xE1, exifPayload))
			} else {
				in = jpegWithAppSegments(t, halvesImage())
			}
			out, code, errStr := runCLI(t, []string{"-", "--strip"}, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if w, h := decodeDims(t, out); w != 32 || h != 16 {
				t.Fatalf("dimensions = %dx%d, want 32x16 (treated as orientation 1)", w, h)
			}
			assertNoMetadata(t, out)
		})
	}
}
