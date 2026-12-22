package main

// Metadata handling (#7): JPEG APP segment preservation, PNG
// iCCP/eXIf extraction, EXIF orientation, and --strip orientation
// baking. Parsers here are tolerant: malformed input stops a scan
// and yields what was collected so far, never a panic, and lengths
// are always checked against the input size before slicing.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// JPEG APP markers preserved by default (see jpegAppSegments).
const (
	markerAPP1  = 0xE1 // EXIF / XMP
	markerAPP2  = 0xE2 // ICC profile
	markerAPP13 = 0xED // IPTC
)

// jpegSegment is one length-delimited JPEG marker segment. payload
// excludes the marker and length bytes; raw is the full segment
// including the 0xFF introducer. Both are sub-slices of the input.
type jpegSegment struct {
	marker  byte
	payload []byte
	raw     []byte
}

// scanJPEGSegments walks length-delimited segments after SOI until
// EOI, truncation, or a malformed length. Standalone markers
// (TEM, RSTn, SOI, EOI) carry no length and are skipped. SOS scan
// data is skipped (handling FF00 stuffing and RSTn restarts) so
// APP segments between scans of a progressive JPEG are still
// found; SOS headers themselves are not returned.
func scanJPEGSegments(data []byte) []jpegSegment {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	var segs []jpegSegment
	for i := 2; i < len(data); {
		if data[i] != 0xFF {
			break
		}
		j := i + 1
		for j < len(data) && data[j] == 0xFF { // fill bytes
			j++
		}
		if j >= len(data) {
			break
		}
		marker := data[j]
		switch {
		case marker == 0x00: // stuffed byte outside scan data: malformed
			return segs
		case marker == 0xDA: // SOS: skip header, then entropy-coded data
			if j+2 >= len(data) {
				return segs
			}
			segLen := int(data[j+1])<<8 | int(data[j+2])
			if segLen < 2 || j+1+segLen > len(data) {
				return segs
			}
			k := j + 1 + segLen
			for k < len(data) {
				if data[k] != 0xFF {
					k++
					continue
				}
				m := k + 1
				for m < len(data) && data[m] == 0xFF {
					m++
				}
				if m >= len(data) {
					return segs
				}
				if data[m] == 0x00 || (data[m] >= 0xD0 && data[m] <= 0xD7) {
					k = m + 1 // stuffed FF byte, or restart marker
					continue
				}
				break
			}
			i = k
			continue
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD9):
			i = j + 1
			continue
		}
		if j+2 >= len(data) {
			return segs
		}
		segLen := int(data[j+1])<<8 | int(data[j+2])
		if segLen < 2 {
			return segs
		}
		end := j + 1 + segLen
		if end > len(data) {
			return segs
		}
		segs = append(segs, jpegSegment{
			marker:  marker,
			payload: data[j+3 : end],
			raw:     data[j-1 : end],
		})
		i = end
	}
	return segs
}

// jpegAppSegments returns the raw APP1 (EXIF/XMP), APP2 (ICC) and
// APP13 (IPTC) segments of a JPEG, in source order. APP0 (JFIF)
// and APP14 (Adobe) are deliberately excluded: cjpeg writes its
// own framing, and a source APP14 colour-transform marker on
// cjpeg's YCbCr output could corrupt colours.
func jpegAppSegments(data []byte) [][]byte {
	var out [][]byte
	for _, seg := range scanJPEGSegments(data) {
		switch seg.marker {
		case markerAPP1, markerAPP2, markerAPP13:
			out = append(out, seg.raw)
		}
	}
	return out
}

// insertJPEGSegments splices raw APP segments into a JPEG right
// after SOI. Non-JPEG input is returned unchanged.
func insertJPEGSegments(jpegData []byte, segments [][]byte) []byte {
	if len(segments) == 0 || len(jpegData) < 2 || jpegData[0] != 0xFF || jpegData[1] != 0xD8 {
		return jpegData
	}
	total := len(jpegData)
	for _, s := range segments {
		total += len(s)
	}
	out := make([]byte, 0, total)
	out = append(out, jpegData[:2]...)
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, jpegData[2:]...)
}

const (
	// maxSegmentPayload is the largest APP segment payload: the
	// 2-byte length field includes itself and caps at 65,535.
	maxSegmentPayload = 65535 - 2
	// iccSegmentHeader is the APP2 ICC identifier plus the
	// chunk-number and total-chunks bytes.
	iccSegmentHeaderLen = len("ICC_PROFILE\x00") + 2
	// maxICCChunkData is the profile bytes per APP2 segment.
	maxICCChunkData = maxSegmentPayload - iccSegmentHeaderLen
	// maxICCProfileBytes bounds decompression: 255 chunks is the
	// most the 1-byte chunk counters can address.
	maxICCProfileBytes = 255 * maxICCChunkData
)

// pngChunk is one PNG chunk; data excludes length, type and CRC.
type pngChunk struct {
	typ  string
	data []byte
}

// scanPNGChunks walks PNG chunks after the signature until IEND or
// truncation. A chunk whose declared length runs past the input
// ends the scan (the chunk is not yielded).
func scanPNGChunks(data []byte) []pngChunk {
	if !bytes.HasPrefix(data, pngSignature) {
		return nil
	}
	var chunks []pngChunk
	for off := len(pngSignature); off+8 <= len(data); {
		length := binary.BigEndian.Uint32(data[off : off+4])
		typ := string(data[off+4 : off+8])
		if uint64(off)+12+uint64(length) > uint64(len(data)) {
			break
		}
		chunks = append(chunks, pngChunk{typ, data[off+8 : off+8+int(length)]})
		off += 12 + int(length)
		if typ == "IEND" {
			break
		}
	}
	return chunks
}

// pngMetadata is what parsePNGMetadata extracted from a PNG.
type pngMetadata struct {
	icc      []byte // decompressed ICC profile, nil if absent
	exif     []byte // raw TIFF bytes from eXIf, nil if absent
	warnings []string
}

// parsePNGMetadata extracts iCCP (zlib-decompressed) and eXIf for
// conversion to JPEG APP2/APP1 segments. Every other ancillary
// chunk (text, time, colour, resolution, unknown) that JPEG cannot
// carry produces a warning instead of being dropped silently, as
// do duplicate, empty, malformed or oversize iCCP/eXIf chunks. The
// one exception is tRNS: transparency is consumed while decoding
// and flattened into the pixels, so nothing is lost.
func parsePNGMetadata(data []byte) pngMetadata {
	var meta pngMetadata
	seenICC, seenExif := false, false
	for _, chunk := range scanPNGChunks(data) {
		switch chunk.typ {
		case "iCCP":
			if seenICC {
				meta.warnings = append(meta.warnings,
					"warning: duplicate PNG iCCP chunk will be ignored")
				continue
			}
			seenICC = true
			profile, err := decodeICCP(chunk.data)
			if err != nil {
				meta.warnings = append(meta.warnings,
					fmt.Sprintf("warning: PNG iCCP chunk cannot be carried into JPEG and will be dropped (%v)", err))
				continue
			}
			if len(profile) == 0 {
				meta.warnings = append(meta.warnings,
					"warning: PNG iCCP chunk contains an empty ICC profile and will be dropped")
				continue
			}
			meta.icc = profile
		case "eXIf":
			if seenExif {
				meta.warnings = append(meta.warnings,
					"warning: duplicate PNG eXIf chunk will be ignored")
				continue
			}
			seenExif = true
			if len(chunk.data) == 0 {
				meta.warnings = append(meta.warnings,
					"warning: PNG eXIf chunk is empty and will be dropped")
				continue
			}
			if len(chunk.data)+len("Exif\x00\x00") > maxSegmentPayload {
				meta.warnings = append(meta.warnings,
					"warning: PNG eXIf chunk is too large for a JPEG APP1 segment and will be dropped")
				continue
			}
			meta.exif = chunk.data
		case "tRNS":
			// Consumed while decoding (alpha flattening); its
			// effect is carried in the pixels, so no warning.
		default:
			if len(chunk.typ) == 4 && chunk.typ[0] >= 'a' && chunk.typ[0] <= 'z' {
				meta.warnings = append(meta.warnings,
					fmt.Sprintf("warning: PNG %s chunk cannot be carried into JPEG and will be dropped", chunk.typ))
			}
		}
	}
	return meta
}

// decodeICCP decompresses an iCCP chunk payload: a null-terminated
// profile name, a zero compression-method byte, then zlib data.
// Decompression is capped at maxICCProfileBytes so a hostile chunk
// cannot allocate unbounded memory.
func decodeICCP(data []byte) ([]byte, error) {
	nul := bytes.IndexByte(data, 0)
	if nul < 0 || nul+1 >= len(data) {
		return nil, errors.New("malformed iCCP chunk")
	}
	if data[nul+1] != 0 {
		return nil, errors.New("unsupported iCCP compression method")
	}
	zr, err := zlib.NewReader(bytes.NewReader(data[nul+2:]))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	profile, err := io.ReadAll(io.LimitReader(zr, int64(maxICCProfileBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(profile) > maxICCProfileBytes {
		return nil, errors.New("ICC profile too large")
	}
	return profile, nil
}

// iccAppSegments splits an ICC profile into standard APP2
// "ICC_PROFILE\0" segments with 1-based chunk numbering.
func iccAppSegments(profile []byte) [][]byte {
	if len(profile) == 0 {
		return nil
	}
	n := (len(profile) + maxICCChunkData - 1) / maxICCChunkData
	if n > 255 {
		return nil
	}
	segments := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		end := min(len(profile), (i+1)*maxICCChunkData)
		payload := make([]byte, 0, iccSegmentHeaderLen+end-i*maxICCChunkData)
		payload = append(payload, "ICC_PROFILE\x00"...)
		payload = append(payload, byte(i+1), byte(n))
		payload = append(payload, profile[i*maxICCChunkData:end]...)
		segments = append(segments, rawSegment(markerAPP2, payload))
	}
	return segments
}

// exifAppSegment wraps raw TIFF bytes as an APP1 "Exif\0\0" segment,
// or nil if they do not fit in one segment.
func exifAppSegment(tiff []byte) []byte {
	if len(tiff) == 0 || len(tiff)+len("Exif\x00\x00") > maxSegmentPayload {
		return nil
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	return rawSegment(markerAPP1, payload)
}

// exifOrientation reads the orientation tag (0x0112) from raw TIFF
// bytes (the payload after "Exif\0\0", or a PNG eXIf chunk),
// accepting both byte orders. Missing or malformed tags, and
// values outside 1..8, are treated safely as 1.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifdOff := uint64(bo.Uint32(tiff[4:8]))
	if ifdOff+2 > uint64(len(tiff)) {
		return 1
	}
	count := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	for k := 0; k < count; k++ {
		off := ifdOff + 2 + uint64(k)*12
		if off+12 > uint64(len(tiff)) {
			return 1
		}
		if bo.Uint16(tiff[off:off+2]) != 0x0112 {
			continue
		}
		if bo.Uint16(tiff[off+2:off+4]) != 3 || // SHORT
			bo.Uint32(tiff[off+4:off+8]) < 1 {
			return 1
		}
		// A lone SHORT value lives in the first two bytes of the
		// 4-byte value field, in file byte order.
		v := int(bo.Uint16(tiff[off+8 : off+10]))
		if v < 1 || v > 8 {
			return 1
		}
		return v
	}
	return 1
}

// jpegExifOrientation returns the orientation from the first EXIF
// APP1 segment of a JPEG, or 1 if there is none or it is malformed.
func jpegExifOrientation(data []byte) int {
	for _, seg := range scanJPEGSegments(data) {
		if seg.marker == markerAPP1 && bytes.HasPrefix(seg.payload, []byte("Exif\x00\x00")) {
			return exifOrientation(seg.payload[len("Exif\x00\x00"):])
		}
	}
	return 1
}

// resetExifOrientation patches the orientation tag (0x0112) in raw
// TIFF bytes to 1 in place when it holds a valid value in 2..8,
// preserving every other byte. Absent or malformed tags (the cases
// exifOrientation treats as 1) are left untouched. The bounds
// checks mirror exifOrientation exactly, so the patcher never
// writes out of range on crafted input.
func resetExifOrientation(tiff []byte) {
	if len(tiff) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return
	}
	ifdOff := uint64(bo.Uint32(tiff[4:8]))
	if ifdOff+2 > uint64(len(tiff)) {
		return
	}
	count := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	for k := 0; k < count; k++ {
		off := ifdOff + 2 + uint64(k)*12
		if off+12 > uint64(len(tiff)) {
			return
		}
		if bo.Uint16(tiff[off:off+2]) != 0x0112 {
			continue
		}
		if bo.Uint16(tiff[off+2:off+4]) != 3 || // SHORT
			bo.Uint32(tiff[off+4:off+8]) < 1 {
			return
		}
		v := int(bo.Uint16(tiff[off+8 : off+10]))
		if v < 2 || v > 8 {
			return
		}
		bo.PutUint16(tiff[off+8:off+10], 1)
		return
	}
}

// resetJpegExifOrientation resets the orientation tag of the first
// EXIF APP1 segment in a JPEG to 1 in place (see
// resetExifOrientation). scanJPEGSegments payloads are sub-slices
// of data, so the write lands in data with no length change; a
// JPEG without EXIF is left untouched and none is invented.
func resetJpegExifOrientation(data []byte) {
	for _, seg := range scanJPEGSegments(data) {
		if seg.marker == markerAPP1 && bytes.HasPrefix(seg.payload, []byte("Exif\x00\x00")) {
			resetExifOrientation(seg.payload[len("Exif\x00\x00"):])
			return
		}
	}
}

// applyOrientationPNM returns pnm with its raster transformed so
// that EXIF orientation is baked into the pixels (orientation 1
// and anything malformed is a no-op). Only the exact 3-line header
// flattenToPNM emits ("P5|P6", "<w> <h>", "255") is transformed;
// anything else is returned unchanged. Channel count is preserved,
// so a grayscale PGM stays a PGM.
func applyOrientationPNM(pnm []byte, orientation int) []byte {
	if orientation < 2 || orientation > 8 {
		return pnm
	}
	var magic, dimsLine string
	rest := pnm
	for i := 0; i < 3; i++ {
		j := bytes.IndexByte(rest, '\n')
		if j < 0 {
			return pnm
		}
		switch i {
		case 0:
			magic = string(rest[:j])
		case 1:
			dimsLine = string(rest[:j])
		case 2:
			if string(rest[:j]) != "255" {
				return pnm
			}
		}
		rest = rest[j+1:]
	}
	var channels int
	switch magic {
	case "P6":
		channels = 3
	case "P5":
		channels = 1
	default:
		return pnm
	}
	dims := strings.Fields(dimsLine)
	if len(dims) != 2 {
		return pnm
	}
	width, err1 := strconv.Atoi(dims[0])
	height, err2 := strconv.Atoi(dims[1])
	if err1 != nil || err2 != nil || width <= 0 || height <= 0 {
		return pnm
	}
	raster := rest
	if int64(width)*int64(height)*int64(channels) > int64(len(raster)) {
		return pnm
	}
	needed := width * height * channels
	dw, dh := width, height
	if orientation >= 5 {
		dw, dh = height, width
	}
	out := make([]byte, 0, needed+32)
	out = append(out, []byte(fmt.Sprintf("%s\n%d %d\n255\n", magic, dw, dh))...)
	body := make([]byte, needed)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = width-1-x, y
			case 3:
				dx, dy = width-1-x, height-1-y
			case 4:
				dx, dy = x, height-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = height-1-y, x
			case 7:
				dx, dy = height-1-y, width-1-x
			case 8:
				dx, dy = y, width-1-x
			}
			src := (y*width + x) * channels
			dst := (dy*dw + dx) * channels
			copy(body[dst:dst+channels], raster[src:src+channels])
		}
	}
	return append(out, body...)
}

func rawSegment(marker byte, payload []byte) []byte {
	seg := []byte{0xFF, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(seg, payload...)
}
