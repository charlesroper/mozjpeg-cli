package main

import (
	"bytes"
	"image/color"
	"strings"
	"testing"
)

// tranStripSeg is one APPn or COM segment before SOS.
type tranStripSeg struct {
	marker  byte
	payload []byte
}

// tranStripSegments walks pre-SOS segments, collecting APPn and COM
// (outputAppSegments is blind to COM).
func tranStripSegments(t *testing.T, data []byte) []tranStripSeg {
	t.Helper()
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Fatalf("not a JPEG: % x", data[:min(4, len(data))])
	}
	var out []tranStripSeg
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
		if (marker >= 0xE0 && marker <= 0xEF) || marker == 0xFE {
			out = append(out, tranStripSeg{marker, data[i+4 : i+2+segLen]})
		}
		i += 2 + segLen
	}
	return out
}

// tranStripFixture is a 3-component JPEG with spliced segments in
// scrambled order (notes §2.2): COM, IPTC APP13, XMP APP1, a source
// APP0 whose payload must not be copied, EXIF APP1, APP14, two ICC
// APP2 chunks, APP7, and a second COM.
func tranStripFixture(t *testing.T) []byte {
	t.Helper()
	img := solidNRGBA(16, 16, color.NRGBA{30, 120, 200, 255})
	exif := append([]byte("Exif\x00\x00"), exifTIFF(6, false)...)
	exif = append(exif, []byte("EXIFUNIQUE")...)
	xmp := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), []byte("XMPUNIQUE")...)
	icc1 := append([]byte("ICC_PROFILE\x00\x01\x01"), []byte("ICCUNIQUE1")...)
	icc2 := append([]byte("ICC_PROFILE\x00\x02\x02"), []byte("ICCUNIQUE2")...)
	app0 := rawAppSegment(0xE0, append([]byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), []byte("APP0UNIQUE")...))
	app14 := rawAppSegment(0xEE, append([]byte("Adobe\x00\x64\x00\x00\x00\x00\x00"), []byte("APP14UNIQUE")...))
	return jpegWithAppSegments(t, img,
		rawAppSegment(0xFE, []byte("COMUNIQUE1")),
		rawAppSegment(0xED, []byte("IPTCUNIQUE")),
		rawAppSegment(0xE1, xmp),
		app0,
		rawAppSegment(0xE1, exif),
		app14,
		rawAppSegment(0xE2, icc1),
		rawAppSegment(0xE2, icc2),
		rawAppSegment(0xE7, []byte("APP7UNIQUE")),
		rawAppSegment(0xFE, []byte("COMUNIQUE2")),
	)
}

var tranStripTokens = []string{
	"EXIFUNIQUE", "XMPUNIQUE", "ICCUNIQUE1", "ICCUNIQUE2",
	"IPTCUNIQUE", "COMUNIQUE1", "COMUNIQUE2", "APP14UNIQUE",
	"APP7UNIQUE", "APP0UNIQUE",
}

// assertTranStripped checks no metadata segment or token survives.
// A guest-written JFIF APP0 is framing, not leakage, so it is the
// only APP/COM segment allowed.
func assertTranStripped(t *testing.T, out []byte) {
	t.Helper()
	for _, tok := range tranStripTokens {
		if bytes.Contains(out, []byte(tok)) {
			t.Fatalf("stripped output contains token %s", tok)
		}
	}
	for _, seg := range tranStripSegments(t, out) {
		if seg.marker != 0xE0 {
			t.Fatalf("stripped output has segment FF%02X payload %q, want only JFIF APP0 framing", seg.marker, seg.payload)
		}
	}
}

func TestTranPreservesAllSegmentsByDefault(t *testing.T) {
	in := tranStripFixture(t)
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if bytes.Contains(out, []byte("APP0UNIQUE")) {
		t.Fatal("output contains source APP0 payload; guest JFIF APP0 must replace it")
	}
	// Pinned against the embedded wasm (notes §2.2): guest JFIF APP0
	// first, then copied segments in source order.
	want := []struct {
		marker byte
		token  string
	}{
		{0xE0, "JFIF\x00"},
		{0xFE, "COMUNIQUE1"},
		{0xED, "IPTCUNIQUE"},
		{0xE1, "XMPUNIQUE"},
		{0xE1, "EXIFUNIQUE"},
		{0xEE, "APP14UNIQUE"},
		{0xE2, "ICCUNIQUE1"},
		{0xE2, "ICCUNIQUE2"},
		{0xE7, "APP7UNIQUE"},
		{0xFE, "COMUNIQUE2"},
	}
	got := tranStripSegments(t, out)
	if len(got) != len(want) {
		t.Fatalf("output APP/COM segments = %v, want %d segments", got, len(want))
	}
	for i, w := range want {
		if got[i].marker != w.marker || !bytes.Contains(got[i].payload, []byte(w.token)) {
			t.Fatalf("segment %d = FF%02X %q, want FF%02X containing %q", i, got[i].marker, got[i].payload, w.marker, w.token)
		}
	}
	sameDecodedPixels(t, in, out)
}

func TestTranStripAloneCountsAsOperation(t *testing.T) {
	in := tranStripFixture(t)
	out, code, errStr := runCLI(t, []string{"tran", "--strip", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	assertTranStripped(t, out)
	sameDecodedPixels(t, in, out)
}

func TestTranStripWithProgressive(t *testing.T) {
	in := tranStripFixture(t)
	out, code, errStr := runCLI(t, []string{"tran", "--strip", "--progressive", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	assertTranStripped(t, out)
	sameDecodedPixels(t, in, out)
}

func TestTranStripMetadataFreeSucceeds(t *testing.T) {
	in := baselineJPEG(t)
	out, code, errStr := runCLI(t, []string{"tran", "--strip", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	assertTranStripped(t, out)
	sameDecodedPixels(t, in, out)
}

func TestTranStripInvalidUsage(t *testing.T) {
	in := tranStripFixture(t)
	for name, args := range map[string][]string{
		"bad bool value": {"tran", "--strip=maybe", "-"},
		"no input":       {"tran", "--strip"},
	} {
		t.Run(name, func(t *testing.T) {
			out, code, errStr := runCLI(t, args, in)
			if code != 1 {
				t.Fatalf("code = %d, want 1 (stderr=%q)", code, errStr)
			}
			if len(out) != 0 {
				t.Fatal("stdout must be empty on usage error")
			}
		})
	}
}

func TestTranStripHelpText(t *testing.T) {
	out, code, _ := runCLI(t, []string{"tran", "--help"}, nil)
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	s := string(out)
	if !strings.Contains(s, "--strip") || !strings.Contains(s, "drop all metadata instead of preserving it") {
		t.Fatalf("tran help %q does not describe --strip like encode mode", s)
	}
	if strings.Contains(s, "orientation is applied") {
		t.Fatalf("tran help %q must not claim encode-style orientation baking", s)
	}
}
