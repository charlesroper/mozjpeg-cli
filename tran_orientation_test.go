package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// exifTIFFWithWidth builds a TIFF header + IFD0 with two entries: the
// orientation SHORT (0x0112) and an ImageWidth LONG (0x0100), in the
// requested byte order, so tests can prove the width tag survives a
// reset byte-for-byte.
func exifTIFFWithWidth(orientation uint16, bigEndian bool, width uint32) []byte {
	var bo binary.ByteOrder = binary.LittleEndian
	tag := "II"
	if bigEndian {
		bo, tag = binary.BigEndian, "MM"
	}
	tiff := make([]byte, 8+2+12+12+4)
	copy(tiff, tag)
	bo.PutUint16(tiff[2:4], 42)
	bo.PutUint32(tiff[4:8], 8)
	bo.PutUint16(tiff[8:10], 2)
	bo.PutUint16(tiff[10:12], 0x0112)
	bo.PutUint16(tiff[12:14], 3) // SHORT
	bo.PutUint32(tiff[14:18], 1)
	bo.PutUint16(tiff[18:20], orientation)
	bo.PutUint16(tiff[22:24], 0x0100)
	bo.PutUint16(tiff[24:26], 4) // LONG
	bo.PutUint32(tiff[26:30], 1)
	bo.PutUint32(tiff[30:34], width)
	return tiff
}

// exifTIFFWithoutOrientation builds a TIFF whose IFD0 holds only an
// ImageWidth entry: no orientation tag to reset or invent.
func exifTIFFWithoutOrientation(bigEndian bool) []byte {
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
	bo.PutUint16(tiff[10:12], 0x0100)
	bo.PutUint16(tiff[12:14], 4) // LONG
	bo.PutUint32(tiff[14:18], 1)
	bo.PutUint32(tiff[18:22], 32)
	return tiff
}

// jpegWithRichEXIF splices an EXIF APP1 carrying the given TIFF after
// SOI of a 32x16 JPEG and returns the JPEG and the EXIF payload.
func jpegWithRichEXIF(t *testing.T, tiff []byte) ([]byte, []byte) {
	t.Helper()
	payload := append([]byte("Exif\x00\x00"), tiff...)
	in := jpegWithAppSegments(t, halvesImage(), rawAppSegment(0xE1, payload))
	return in, payload
}

// exifPayloadOf returns the payload of the first EXIF APP1 segment
// in data, or nil if there is none.
func exifPayloadOf(t *testing.T, data []byte) []byte {
	t.Helper()
	for _, p := range payloadsForMarker(outputAppSegments(t, data), 0xE1) {
		if bytes.HasPrefix(p, []byte("Exif\x00\x00")) {
			return p
		}
	}
	return nil
}

func TestTranRotateFlipResetsOrientationTo1(t *testing.T) {
	const width = 9999
	ops := []struct {
		name         string
		args         []string
		wantW, wantH int
	}{
		{"rotate 90", []string{"tran", "--rotate", "90", "-"}, 16, 32},
		{"rotate 180", []string{"tran", "--rotate", "180", "-"}, 32, 16},
		{"rotate 270", []string{"tran", "--rotate", "270", "-"}, 16, 32},
		{"flip horizontal", []string{"tran", "--flip", "horizontal", "-"}, 32, 16},
		{"flip vertical", []string{"tran", "--flip", "vertical", "-"}, 32, 16},
		{"rotate 90 flip horizontal", []string{"tran", "--rotate", "90", "--flip", "horizontal", "-"}, 16, 32},
	}
	for _, bigEndian := range []bool{false, true} {
		order := "little-endian"
		if bigEndian {
			order = "big-endian"
		}
		in, _ := jpegWithRichEXIF(t, exifTIFFWithWidth(6, bigEndian, width))
		want := append([]byte("Exif\x00\x00"), exifTIFFWithWidth(1, bigEndian, width)...)
		for _, op := range ops {
			t.Run(order+"/"+op.name, func(t *testing.T) {
				out, code, errStr := runCLI(t, op.args, in)
				if code != 0 {
					t.Fatalf("code = %d, stderr = %q", code, errStr)
				}
				if w, h := decodeDims(t, out); w != op.wantW || h != op.wantH {
					t.Fatalf("dimensions = %dx%d, want %dx%d", w, h, op.wantW, op.wantH)
				}
				if got := jpegExifOrientation(out); got != 1 {
					t.Fatalf("orientation = %d, want 1 (reset after %s)", got, op.name)
				}
				// Every byte except the orientation value must be
				// unchanged, including the ImageWidth tag: the
				// whole payload must equal the orientation-1 build.
				if got := exifPayloadOf(t, out); !bytes.Equal(got, want) {
					t.Fatalf("EXIF payload = % x, want % x (only orientation reset to 1)", got, want)
				}
			})
		}
	}
}

func TestTranProgressiveOnlyLeavesOrientation(t *testing.T) {
	for _, bigEndian := range []bool{false, true} {
		in, payload := jpegWithRichEXIF(t, exifTIFFWithWidth(6, bigEndian, 9999))
		out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, in)
		if code != 0 {
			t.Fatalf("bigEndian=%v: code = %d, stderr = %q", bigEndian, code, errStr)
		}
		if got := jpegExifOrientation(out); got != 6 {
			t.Fatalf("bigEndian=%v: orientation = %d, want 6 (progressive-only never resets)", bigEndian, got)
		}
		if got := exifPayloadOf(t, out); !bytes.Equal(got, payload) {
			t.Fatalf("bigEndian=%v: EXIF payload = % x, want untouched % x", bigEndian, got, payload)
		}
	}
}

func TestTranStripWithRotateDropsEXIF(t *testing.T) {
	in, _ := jpegWithRichEXIF(t, exifTIFFWithWidth(6, false, 9999))
	out, code, errStr := runCLI(t, []string{"tran", "--rotate", "90", "--strip", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 16 || h != 32 {
		t.Fatalf("dimensions = %dx%d, want 16x32 (rotation still applied)", w, h)
	}
	if got := exifPayloadOf(t, out); got != nil {
		t.Fatalf("strip output carries EXIF payload % x, want none", got)
	}
}

func TestTranRotateWithoutEXIFSucceeds(t *testing.T) {
	in := jpegWithAppSegments(t, halvesImage())
	out, code, errStr := runCLI(t, []string{"tran", "--rotate", "90", "-"}, in)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 16 || h != 32 {
		t.Fatalf("dimensions = %dx%d, want 16x32", w, h)
	}
	if got := exifPayloadOf(t, out); got != nil {
		t.Fatalf("rotate invented EXIF payload % x, want none", got)
	}
}

func FuzzResetJpegExifOrientation(f *testing.F) {
	withEXIF := func(tiff []byte) []byte {
		payload := append([]byte("Exif\x00\x00"), tiff...)
		data := []byte{0xFF, 0xD8}
		data = append(data, rawAppSegment(0xE1, payload)...)
		return append(data, 0xFF, 0xD9)
	}
	f.Add(withEXIF(exifTIFF(6, false)))
	f.Add(withEXIF(exifTIFF(3, true)))
	f.Add(withEXIF(exifTIFFWithWidth(8, true, 9999)))
	f.Add(withEXIF(exifTIFF(1, false)))
	f.Add(withEXIF([]byte("not a TIFF at all")))
	f.Add([]byte{})
	f.Add([]byte("not a jpeg"))
	f.Add([]byte{0xFF, 0xD8})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x08, 'E', 'x', 'i', 'f'})
	f.Fuzz(func(t *testing.T, data []byte) {
		orig := append([]byte(nil), data...)
		before := jpegExifOrientation(orig)
		work := append([]byte(nil), data...)
		resetJpegExifOrientation(work) // must never panic or write out of range
		if len(work) != len(orig) {
			t.Fatalf("length changed: %d -> %d", len(orig), len(work))
		}
		after := jpegExifOrientation(work)
		if after < 1 || after > 8 {
			t.Fatalf("orientation %d out of range after patch", after)
		}
		if before >= 2 {
			if after != 1 {
				t.Fatalf("valid orientation %d read back as %d after patch, want 1", before, after)
			}
			diff := 0
			for i := range orig {
				if work[i] != orig[i] {
					diff++
				}
			}
			if diff > 2 {
				t.Fatalf("patch changed %d bytes, want at most the 2 value bytes", diff)
			}
		} else if !bytes.Equal(work, orig) {
			t.Fatal("absent/malformed/already-1 orientation must leave bytes untouched")
		}
	})
}

func TestTranRotateMalformedEXIFUntouched(t *testing.T) {
	wrongType := exifTIFFWithWidth(6, false, 9999)
	binary.LittleEndian.PutUint16(wrongType[12:14], 4) // LONG, not SHORT
	zeroCount := exifTIFFWithWidth(6, false, 9999)
	binary.LittleEndian.PutUint32(zeroCount[14:18], 0)
	cases := map[string][]byte{
		"garbage TIFF":          append([]byte("Exif\x00\x00"), []byte("not a TIFF at all, honestly")...),
		"truncated header":      append([]byte("Exif\x00\x00"), []byte("II*\x00")...),
		"out of range 9":        append([]byte("Exif\x00\x00"), exifTIFFWithWidth(9, false, 9999)...),
		"zero":                  append([]byte("Exif\x00\x00"), exifTIFFWithWidth(0, true, 9999)...),
		"wrong type LONG":       append([]byte("Exif\x00\x00"), wrongType...),
		"zero count":            append([]byte("Exif\x00\x00"), zeroCount...),
		"no orientation tag":    append([]byte("Exif\x00\x00"), exifTIFFWithoutOrientation(false)...),
		"already orientation 1": append([]byte("Exif\x00\x00"), exifTIFFWithWidth(1, true, 9999)...),
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			in := jpegWithAppSegments(t, halvesImage(), rawAppSegment(0xE1, payload))
			out, code, errStr := runCLI(t, []string{"tran", "--rotate", "90", "-"}, in)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errStr)
			}
			if got := exifPayloadOf(t, out); !bytes.Equal(got, payload) {
				t.Fatalf("EXIF payload = % x, want untouched % x", got, payload)
			}
		})
	}
}
