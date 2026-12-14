# mozjpeg-cli

A portable encoder that converts PNG, JPEG and binary PPM/PGM images to JPEG with an embedded MozJPEG WebAssembly module.

## Language

### Metadata and orientation

**APP segment**:
A length-delimited metadata segment in a JPEG file, identified by an APP marker (APP0 to APP15).

**Preserved segment**:
An APP1 (EXIF or XMP), APP2 (ICC profile) or APP13 (IPTC) segment copied unchanged from the input to the output. Source APP0 (JFIF) and APP14 (Adobe) segments are never preserved, because the encoder writes its own framing and colour-transform semantics.
_Avoid_: copied segment, metadata block

**EXIF**:
Structured camera metadata carried in a JPEG APP1 segment or a PNG eXIf chunk. Its **orientation** tag is the only part read by the encoder.

**Orientation**:
The EXIF tag (0x0112) with a value from 1 to 8 describing how stored pixels must be transformed for display. A missing or malformed tag is treated as orientation 1.
_Avoid_: rotation tag, EXIF rotation

**Orientation baking**:
Applying a non-1 **orientation** directly to the pixels before encoding so the image displays correctly without metadata. Happens only under `--strip`.
_Avoid_: auto-rotate, autorotation

**Strip** (`--strip`):
The explicit flag that removes all metadata from the output JPEG and bakes any non-1 **orientation** into the pixels.

**ICC profile**:
A colour profile carried in a JPEG APP2 segment (`ICC_PROFILE\0`) or a PNG iCCP chunk, preserved verbatim so colours are interpreted correctly without converting pixels.

**Uncarriable chunk**:
A PNG ancillary chunk with no JPEG counterpart, such as text, time, resolution or colour chunks. Encoding warns on stderr rather than dropping it silently.
_Avoid_: dropped chunk

### Pixels and colour

**Alpha flattening**:
Compositing transparent pixels onto the `--background` colour before encoding, because JPEG has no alpha channel.
_Avoid_: background flattening

**PNM**:
A binary PPM (P6, RGB) or PGM (P5, grayscale) pixel stream, the form in which pixels are passed to the encoder.
_Avoid_: netpbm

**Pixel cap**:
The 100 megapixel limit on input dimensions, checked before decoding.
_Avoid_: max size

### Output

**Default output**:
The path written when `--output` is omitted: a non-JPEG input replaces its extension with `.jpg`; a JPEG input becomes `<base>.mozjpeg.jpg` so the source is not overwritten.

**Atomic write**:
Writing the output to a temporary file in the destination directory and renaming it into place, so an interrupted write never leaves a truncated destination.
