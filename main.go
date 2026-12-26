// Command mozjpeg encodes images to JPEG with MozJPEG.
// PNG and JPEG inputs are decoded and re-serialised as PPM/PGM for
// cjpeg; binary PPM/PGM inputs pass through unchanged.
//
// Layout deviation (PLAN.md §Architecture; AGENTS.md requires naming
// the owning ticket): the plan puts parsing in cmd/mozjpeg and logic
// in internal/cli (decoding in internal/encode), but the root
// package-main layout from #4 is retained through #5, #6's decode
// pipeline, and #7's metadata module (metadata.go); extraction to
// the planned packages is deferred.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // register JPEG decoding
	_ "image/png"  // register PNG decoding
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"github.com/charlesroper/mozjpeg-cli/internal/wasm"
)

const usageText = `Usage: mozjpeg [flags] <input>

Encode a PNG, JPEG, or binary PPM (P6) or PGM (P5) image to JPEG using MozJPEG.
Transparent pixels are flattened onto --background.

Input "-" reads from stdin; with no --output the JPEG is written to stdout.

Subcommands:
  tran    losslessly transform a JPEG (see "mozjpeg tran --help")
`

// version is the tool version, set by release builds via
// -ldflags "-X main.version=...".
var version = "0.1.0-dev"

// mozJPEGVersion is the version of the embedded cjpeg.wasm encoder.
const mozJPEGVersion = "4.1.1"

// sampleFactors maps --sample names to cjpeg's HxV sampling factors
// for the first (luma) component: 4:2:0 = 2x2, 4:2:2 = 2x1, 4:4:4 = 1x1.
var sampleFactors = map[string]string{"4:2:0": "2x2", "4:2:2": "2x1", "4:4:4": "1x1"}

type options struct {
	quality     int
	output      string
	progressive bool
	baseline    bool
	sample      string
	grayscale   bool
	background  [3]byte
	strip       bool
	force       bool
	help        bool
	showVersion bool
	input       string
}

// parseFlags parses args with pflag (flags may appear before or after
// the positional input) and validates them. The returned FlagSet lets
// the caller print defaults for usage output. A usage error is
// returned for bad flags, an out-of-range quality, an invalid
// --sample, --progressive and --baseline together, or a wrong number
// of positional inputs. Value validation runs before --help and
// --version short-circuit the input-count check.
func parseFlags(args []string) (options, *pflag.FlagSet, error) {
	fs := pflag.NewFlagSet("mozjpeg", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SortFlags = false
	quality := fs.IntP("quality", "q", 85, "JPEG quality (1-100)")
	output := fs.StringP("output", "o", "", "output JPEG path ('-' for stdout); default: input name with .jpg extension, or stdout for '-' input")
	progressive := fs.Bool("progressive", true, "write a progressive JPEG")
	baseline := fs.Bool("baseline", false, "write a baseline JPEG")
	sample := fs.String("sample", "4:2:0", "chroma subsampling: 4:2:0, 4:2:2 or 4:4:4")
	grayscale := fs.Bool("grayscale", false, "encode a grayscale JPEG")
	background := fs.String("background", "#ffffff", "background colour (#rrggbb) for flattening transparency")
	strip := fs.Bool("strip", false, "drop all metadata instead of preserving it (EXIF orientation is applied to the pixels)")
	force := fs.Bool("force", false, "overwrite an existing output file")
	showVersion := fs.Bool("version", false, "print version information and exit")
	help := fs.BoolP("help", "h", false, "show help")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		return options{}, fs, err
	}
	opts := options{
		quality:     *quality,
		output:      *output,
		sample:      *sample,
		grayscale:   *grayscale,
		strip:       *strip,
		force:       *force,
		help:        *help,
		showVersion: *showVersion,
	}
	if fs.Changed("progressive") && fs.Changed("baseline") && *progressive && *baseline {
		return opts, fs, fmt.Errorf("--progressive and --baseline cannot be used together")
	}
	// --baseline, or an explicit --progressive=false, selects baseline.
	opts.baseline = (*baseline && fs.Changed("baseline")) || (fs.Changed("progressive") && !*progressive)
	opts.progressive = !opts.baseline
	if opts.quality < 1 || opts.quality > 100 {
		return opts, fs, fmt.Errorf("quality must be between 1 and 100, got %d", opts.quality)
	}
	if _, ok := sampleFactors[opts.sample]; !ok {
		return opts, fs, fmt.Errorf("invalid --sample %q (want 4:2:0, 4:2:2 or 4:4:4)", opts.sample)
	}
	bg, err := parseBackground(*background)
	if err != nil {
		return opts, fs, err
	}
	opts.background = bg
	if fs.Changed("output") && *output == "" {
		return opts, fs, fmt.Errorf("--output must not be empty")
	}
	if opts.help || opts.showVersion {
		return opts, fs, nil
	}
	if fs.NArg() != 1 {
		return opts, fs, fmt.Errorf("expected exactly one input file")
	}
	opts.input = fs.Arg(0)
	return opts, fs, nil
}

// parseBackground parses a #rrggbb colour for alpha flattening.
func parseBackground(s string) ([3]byte, error) {
	var rgb [3]byte
	if len(s) != 7 || s[0] != '#' {
		return rgb, fmt.Errorf("invalid --background %q (want #rrggbb, e.g. #ffffff)", s)
	}
	for i := range rgb {
		v, err := strconv.ParseUint(s[1+i*2:3+i*2], 16, 8)
		if err != nil {
			return rgb, fmt.Errorf("invalid --background %q (want #rrggbb, e.g. #ffffff)", s)
		}
		rgb[i] = byte(v)
	}
	return rgb, nil
}

func versionText() string {
	v := version
	if v == "" {
		v = "(devel)"
	}
	wazyVersion := "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/samyfodil/wazy" {
				wazyVersion = dep.Version
			}
		}
	}
	sum := sha256.Sum256(wasm.ModuleBytes())
	tranSum := sha256.Sum256(wasm.JpegtranModuleBytes())
	return fmt.Sprintf("mozjpeg %s\nMozJPEG version %s\nwazy version %s\ncjpeg.wasm sha256 %s\njpegtran.wasm sha256 %s\nGo %s\nOS/arch %s/%s\n",
		v, mozJPEGVersion, wazyVersion, hex.EncodeToString(sum[:]), hex.EncodeToString(tranSum[:]), runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

// cjpegArgs translates validated options to cjpeg switches.
func cjpegArgs(o options) []string {
	args := []string{"-quality", strconv.Itoa(o.quality)}
	if o.baseline {
		args = append(args, "-baseline")
	} else {
		args = append(args, "-progressive")
	}
	if o.grayscale {
		args = append(args, "-grayscale")
	}
	return append(args, "-sample", sampleFactors[o.sample])
}

const tranUsageText = `Usage: mozjpeg tran [flags] <input>

Losslessly transform a JPEG's stored pixels: re-pack as progressive,
rotate, flip, crop, or strip metadata. Metadata is
preserved unless --strip is given. When --rotate and --flip are
combined, the image is rotated first and then flipped. --crop is in
stored-image coordinates, applied before any rotation or flip
regardless of flag order, and must be block-aligned: x, y, width
and height must each align to the image's MCU block grid. Rotate
or flip on dimensions that are not block-grid multiples can leave
edge pixels not exactly rearranged.

Input "-" reads from stdin; with no --output the JPEG is written to stdout.
`

type tranOptions struct {
	progressive bool
	rotate      int
	flip        string
	crop        cropRect
	cropSet     bool
	strip       bool
	output      string
	force       bool
	help        bool
	input       string
}

// hasGeometric reports whether a rotate or flip was requested.
func (o tranOptions) hasGeometric() bool {
	return o.rotate != 0 || o.flip != ""
}

// cropRect is a --crop rectangle: width x height + x + y, in
// stored-image coordinates.
type cropRect struct {
	w, h, x, y int
}

func (r cropRect) String() string {
	return fmt.Sprintf("%dx%d+%d+%d", r.w, r.h, r.x, r.y)
}

// parseTranFlags parses tran args and validates them (see
// parseFlags for encode mode). A bare tran with no operation is a
// usage error, as is a wrong number of positional inputs.
func parseTranFlags(args []string) (tranOptions, *pflag.FlagSet, error) {
	fs := pflag.NewFlagSet("mozjpeg tran", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SortFlags = false
	progressive := fs.Bool("progressive", false, "re-pack as a progressive JPEG (decoded pixels unchanged)")
	rotate := fs.Int("rotate", 0, "rotate stored pixels clockwise by 90, 180 or 270 degrees")
	flip := fs.String("flip", "", "flip stored pixels: horizontal mirrors left-right (each row reversed), vertical mirrors top-bottom (each column reversed)")
	cropFlag := fs.String("crop", "", "crop stored pixels first (stored-image coordinates, before --rotate/--flip) to a block-aligned rectangle WxH+X+Y; x, y, width and height must each align to the MCU block grid")
	strip := fs.Bool("strip", false, "drop all metadata instead of preserving it")
	output := fs.StringP("output", "o", "", "output JPEG path ('-' for stdout); default: input name with .tran.jpg extension, or stdout for '-' input")
	force := fs.Bool("force", false, "overwrite an existing output file")
	help := fs.BoolP("help", "h", false, "show help")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		return tranOptions{}, fs, err
	}
	opts := tranOptions{
		progressive: *progressive,
		rotate:      *rotate,
		flip:        *flip,
		strip:       *strip,
		output:      *output,
		force:       *force,
		help:        *help,
	}
	if fs.Changed("output") && *output == "" {
		return opts, fs, fmt.Errorf("--output must not be empty")
	}
	if fs.Changed("rotate") && *rotate != 90 && *rotate != 180 && *rotate != 270 {
		return opts, fs, fmt.Errorf("--rotate must be 90, 180 or 270, got %d", *rotate)
	}
	if fs.Changed("flip") && *flip != "horizontal" && *flip != "vertical" {
		return opts, fs, fmt.Errorf("invalid --flip %q (want horizontal or vertical)", *flip)
	}
	if fs.Changed("crop") {
		rect, err := parseCrop(*cropFlag)
		if err != nil {
			return opts, fs, err
		}
		opts.crop, opts.cropSet = rect, true
	}
	if opts.help {
		return opts, fs, nil
	}
	if !opts.progressive && !opts.hasGeometric() && !opts.cropSet && !opts.strip {
		return opts, fs, fmt.Errorf("no operation specified (want --progressive, --rotate, --flip, --crop or --strip)")
	}
	if fs.NArg() != 1 {
		return opts, fs, fmt.Errorf("expected exactly one input file")
	}
	opts.input = fs.Arg(0)
	return opts, fs, nil
}

// parseCrop parses the strict --crop grammar WxH+X+Y: all four
// unsigned decimal fields required, lowercase x, '+' offsets only.
// Unlike jpegtran's lenient grammar, omitted, negative or uppercase
// forms are rejected, as are overflowing values. Zero width/height
// are rejected here so the value fails before --help (see
// validateCropRect's duplicate check, kept as a guard).
func parseCrop(s string) (cropRect, error) {
	const maxField = 1<<31 - 1
	var rect cropRect
	i := 0
	field := func(dst *int) bool {
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		val := int64(0)
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			val = val*10 + int64(s[i]-'0')
			if val > maxField {
				return false
			}
			i++
		}
		*dst = int(val)
		return true
	}
	expect := func(c byte) bool {
		if i >= len(s) || s[i] != c {
			return false
		}
		i++
		return true
	}
	if !field(&rect.w) || !expect('x') || !field(&rect.h) ||
		!expect('+') || !field(&rect.x) || !expect('+') || !field(&rect.y) ||
		i != len(s) {
		return cropRect{}, fmt.Errorf("invalid --crop %q (want WxH+X+Y, e.g. 16x16+8+8)", s)
	}
	if rect.w == 0 || rect.h == 0 {
		return cropRect{}, fmt.Errorf("invalid --crop %s: width and height must be positive", rect)
	}
	return rect, nil
}

// validateCropRect checks a parsed crop against the input's SOF:
// positive size, inside the image, and strictly block-aligned —
// x, y, w and h each a multiple of the MCU grid. Edge-terminating
// partial rectangles are rejected: perfect crop means aligned.
func validateCropRect(r cropRect, info jpegSOFGeometry) error {
	if r.w <= 0 || r.h <= 0 {
		return fmt.Errorf("invalid --crop %s: width and height must be positive", r)
	}
	if int64(r.x)+int64(r.w) > int64(info.width) || int64(r.y)+int64(r.h) > int64(info.height) {
		return fmt.Errorf("invalid --crop %s: rectangle exceeds image bounds %dx%d", r, info.width, info.height)
	}
	if r.x%info.mcuW != 0 || r.y%info.mcuH != 0 || r.w%info.mcuW != 0 || r.h%info.mcuH != 0 {
		return fmt.Errorf("invalid --crop %s: rectangle is not block-aligned to the %dx%d MCU grid (x, y, width and height must each be a multiple of the MCU size)", r, info.mcuW, info.mcuH)
	}
	return nil
}

// tranArgs translates validated options to jpegtran switches. jpegtran's
// default is -copy comments, which would silently drop metadata, so
// -copy all is passed explicitly unless --strip selects -copy none.
// Strip never bakes EXIF orientation into the pixels. A crop set on
// the options is passed in the same invocation (single-pass path);
// callers combining crop with a geometric transform clear it and run
// a separate crop-first pass instead (see runTran).
func tranArgs(o tranOptions) []string {
	copyMode := "all"
	if o.strip {
		copyMode = "none"
	}
	args := []string{"-copy", copyMode}
	if o.progressive {
		args = append(args, "-progressive")
	}
	if o.cropSet {
		args = append(args, "-crop", o.crop.String())
	}
	return append(args, netTransformArgs(o.rotate, o.flip)...)
}

// netTransformArgs composes --rotate/--flip into the single geometric
// switch jpegtran executes. Composition is rotate first, then flip;
// never pass -perfect or -trim (they would reject or alter transforms
// on non-MCU-multiple dimensions).
func netTransformArgs(rotate int, flip string) []string {
	if flip != "" && rotate != 0 {
		switch flip {
		case "horizontal":
			switch rotate {
			case 90:
				return []string{"-transpose"}
			case 180:
				return []string{"-flip", "vertical"}
			case 270:
				return []string{"-transverse"}
			}
		case "vertical":
			switch rotate {
			case 90:
				return []string{"-transverse"}
			case 180:
				return []string{"-flip", "horizontal"}
			case 270:
				return []string{"-transpose"}
			}
		}
	}
	if rotate != 0 {
		return []string{"-rotate", strconv.Itoa(rotate)}
	}
	if flip != "" {
		return []string{"-flip", flip}
	}
	return nil
}

func defaultTranOutput(input string) string {
	return strings.TrimSuffix(input, filepath.Ext(input)) + ".tran.jpg"
}

// runTran is tran mode: JPEG-only by content (SOI sniff), the same
// output-safety contract as encode mode, jpegtran over WASI stdin.
// Order: parse, TTY refusal, read input, sniff, pixel cap, crop
// validation, output checks, guest, write. Crop combined with a
// geometric transform runs two guest passes (see below); every other
// combination is one pass. Exit codes mirror encode mode.
func runTran(args []string, stdin io.Reader, stdout, stderr io.Writer, isTTY bool) int {
	opts, fs, err := parseTranFlags(args)
	usage := func(w io.Writer) {
		fmt.Fprint(w, tranUsageText)
		var b bytes.Buffer
		fs.SetOutput(&b)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
		fmt.Fprint(w, b.String())
	}
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg tran: %v\n", err)
		usage(stderr)
		return 1
	}
	if opts.help {
		usage(stdout)
		return 0
	}

	input := opts.input
	toStdout := opts.output == "-" || (opts.output == "" && input == "-")
	if toStdout && isTTY {
		fmt.Fprintln(stderr, "mozjpeg tran: refusing to write binary JPEG to a terminal; use -o <file> or redirect stdout")
		usage(stderr)
		return 1
	}

	var data []byte
	if input == "-" {
		data, err = io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "mozjpeg tran: read stdin: %v\n", err)
			return 2
		}
	} else {
		data, err = os.ReadFile(input)
		if err != nil {
			fmt.Fprintf(stderr, "mozjpeg tran: read %s: %v\n", input, err)
			return 2
		}
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		fmt.Fprintln(stderr, "mozjpeg tran: unsupported input format (supported format: JPEG)")
		return 2
	}

	// Pixel-cap and crop validation need the input's dimensions
	// (and, for crop, its sampling grid), so they run after the SOI
	// sniff but before any output check or guest invocation: an
	// over-cap input (exit 2) or a misaligned crop (exit 1) must
	// never create or modify an output file. The cap is checked
	// before crop validation. Without a parseable SOF there is
	// nothing to check against, so host validation is skipped and
	// the guest reports the invalid input (exit 2, guest stderr).
	if info, ok := jpegSOFInfo(data); ok {
		if int64(info.width)*int64(info.height) > maxPixels {
			fmt.Fprintf(stderr, "mozjpeg tran: JPEG image %dx%d exceeds the 100 megapixel limit\n", info.width, info.height)
			return 2
		}
		if opts.cropSet {
			if err := validateCropRect(opts.crop, info); err != nil {
				fmt.Fprintf(stderr, "mozjpeg tran: %v\n", err)
				usage(stderr)
				return 1
			}
		}
	}

	outPath := opts.output
	if outPath == "" && !toStdout {
		outPath = defaultTranOutput(input)
	}
	if !toStdout && !opts.force {
		if input != "-" && samePath(input, outPath) {
			fmt.Fprintf(stderr, "mozjpeg tran: refusing to overwrite input file %s (use --force or a different --output)\n", outPath)
			return 2
		}
		if _, err := os.Lstat(outPath); err == nil {
			fmt.Fprintf(stderr, "mozjpeg tran: refusing to overwrite existing file %s (use --force or a different --output)\n", outPath)
			return 2
		}
	}

	// Crop combined with a geometric transform takes two guest
	// passes. jpegtran interprets -crop in destination coordinates
	// when a transform is present in the same invocation, but our
	// contract is stored coordinates, crop first — so pass 1 crops
	// alone with the stored rectangle (never -perfect/-trim, which
	// do not validate crop alignment), and pass 2 applies the net
	// transform with the user's -progressive/-copy selection. Crop
	// without a geometric transform is a single pass with the
	// stored rectangle and the user's flags.
	var jpegData []byte
	if opts.cropSet && opts.hasGeometric() {
		cropped, passErr := wasm.Transform(bytes.NewReader(data), "-copy", "all", "-crop", opts.crop.String())
		if passErr != nil {
			fmt.Fprintf(stderr, "mozjpeg tran: transform: %v\n", passErr)
			return 2
		}
		secondPass := opts
		secondPass.cropSet = false
		jpegData, err = wasm.Transform(bytes.NewReader(cropped), tranArgs(secondPass)...)
	} else {
		jpegData, err = wasm.Transform(bytes.NewReader(data), tranArgs(opts)...)
	}
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg tran: transform: %v\n", err)
		return 2
	}

	// A rotate/flip changes how stored pixels map to the display,
	// so a stale non-1 orientation would make viewers apply it a
	// second time: patch it to 1 in place. Strip runs never reset
	// (the tag is already gone with all other metadata); absent or
	// malformed orientation is treated as 1 and left untouched.
	if opts.hasGeometric() && !opts.strip {
		resetJpegExifOrientation(jpegData)
	}

	if toStdout {
		if _, err := stdout.Write(jpegData); err != nil {
			fmt.Fprintf(stderr, "mozjpeg tran: write stdout: %v\n", err)
			return 2
		}
		return 0
	}
	if err := writeFileAtomic(outPath, jpegData, opts.force); err != nil {
		fmt.Fprintf(stderr, "mozjpeg tran: write %s: %v\n", outPath, err)
		return 2
	}
	return 0
}

// Run is the testable CLI entrypoint. Exit codes: 0 success,
// 1 usage error, 2 I/O, validation or encode error.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, isTTY bool) int {
	if len(args) > 0 && args[0] == "tran" {
		return runTran(args[1:], stdin, stdout, stderr, isTTY)
	}
	opts, fs, err := parseFlags(args)
	usage := func(w io.Writer) {
		fmt.Fprint(w, usageText)
		var b bytes.Buffer
		fs.SetOutput(&b)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
		fmt.Fprint(w, b.String())
	}
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg: %v\n", err)
		usage(stderr)
		return 1
	}
	if opts.help {
		usage(stdout)
		return 0
	}
	if opts.showVersion {
		fmt.Fprint(stdout, versionText())
		return 0
	}

	input := opts.input
	toStdout := opts.output == "-" || (opts.output == "" && input == "-")
	if toStdout && isTTY {
		fmt.Fprintln(stderr, "mozjpeg: refusing to write binary JPEG to a terminal; use -o <file> or redirect stdout")
		usage(stderr)
		return 1
	}

	outPath := opts.output
	if outPath == "" && !toStdout {
		outPath = defaultOutput(input)
	}
	if !toStdout && !opts.force {
		if input != "-" && samePath(input, outPath) {
			fmt.Fprintf(stderr, "mozjpeg: refusing to overwrite input file %s (use --force or a different --output)\n", outPath)
			return 2
		}
		if _, err := os.Lstat(outPath); err == nil {
			fmt.Fprintf(stderr, "mozjpeg: refusing to overwrite existing file %s (use --force or a different --output)\n", outPath)
			return 2
		}
	}

	var data []byte
	if input == "-" {
		data, err = io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "mozjpeg: read stdin: %v\n", err)
			return 2
		}
	} else {
		data, err = os.ReadFile(input)
		if err != nil {
			fmt.Fprintf(stderr, "mozjpeg: read %s: %v\n", input, err)
			return 2
		}
	}

	pnmData, segments, warnings, err := prepareInput(data, opts.background, opts.strip)
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg: %v\n", err)
		return 2
	}
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "mozjpeg: %s\n", warning)
	}

	jpeg, err := wasm.Encode(bytes.NewReader(pnmData), cjpegArgs(opts)...)
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg: encode: %v\n", err)
		return 2
	}
	jpeg = insertJPEGSegments(jpeg, segments)

	if toStdout {
		if _, err := stdout.Write(jpeg); err != nil {
			fmt.Fprintf(stderr, "mozjpeg: write stdout: %v\n", err)
			return 2
		}
		return 0
	}

	if err := writeFileAtomic(outPath, jpeg, opts.force); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: write %s: %v\n", outPath, err)
		return 2
	}
	return 0
}

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// supportedFormats names the accepted inputs in rejection errors.
const supportedFormats = "PNG, JPEG, PPM/PGM"

// errCMYKJPEG rejects four-component JPEGs, which would need colour
// management we do not do; colours must never be silently mangled.
var errCMYKJPEG = errors.New("CMYK JPEG images are not supported")

// prepareInput sniffs the input format from its bytes. Binary PPM/PGM
// passes through unchanged after validation; PNG/JPEG is decoded,
// alpha-flattened onto bg, and serialised as PPM/PGM for cjpeg. It
// also returns raw APP segments to splice into the encoded JPEG
// (JPEG APP1/APP2/APP13, or PNG iCCP/eXIf converted to APP2/APP1)
// and warnings (16-bit downconversion, uncarriable PNG metadata)
// for stderr on success. With strip set, no segments are returned
// and any EXIF orientation is baked into the returned pixels.
func prepareInput(data []byte, bg [3]byte, strip bool) (pnm []byte, segments [][]byte, warnings []string, err error) {
	if start := pnmStart(data); start >= 0 {
		sub := data[start:]
		if _, _, err := parseBinaryPNM(sub); err != nil {
			return nil, nil, nil, err
		}
		return sub, nil, nil, nil
	}
	isPNG := bytes.HasPrefix(data, pngSignature)
	isJPEG := len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8
	if !isPNG && !isJPEG {
		return nil, nil, nil, fmt.Errorf("unsupported input format (supported formats: %s)", supportedFormats)
	}
	kind := "JPEG"
	if isPNG {
		kind = "PNG"
	}
	if isJPEG && jpegSOFComponents(data) == 4 {
		return nil, nil, nil, errCMYKJPEG
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid %s image: %v", kind, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, nil, nil, fmt.Errorf("invalid %s image: bad dimensions %dx%d", kind, cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, nil, nil, fmt.Errorf("%s image %dx%d exceeds the 100 megapixel limit", kind, cfg.Width, cfg.Height)
	}
	if format == "png" && pngBitDepth(data) == 16 {
		warnings = append(warnings, "warning: 16-bit PNG downconverted to 8-bit with rounding")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid %s image: %v", kind, err)
	}
	if _, ok := img.(*image.CMYK); ok {
		return nil, nil, nil, errCMYKJPEG
	}
	pnm = flattenToPNM(img, bg)
	if isJPEG {
		if strip {
			pnm = applyOrientationPNM(pnm, jpegExifOrientation(data))
		} else {
			segments = jpegAppSegments(data)
		}
	}
	if isPNG {
		meta := parsePNGMetadata(data)
		// Metadata that cannot be carried into JPEG warns even
		// under --strip: dropping is explicit, but never silent
		// about what had no JPEG home to begin with.
		warnings = append(warnings, meta.warnings...)
		if strip {
			pnm = applyOrientationPNM(pnm, exifOrientation(meta.exif))
		} else {
			segments = append(segments, iccAppSegments(meta.icc)...)
			if seg := exifAppSegment(meta.exif); seg != nil {
				segments = append(segments, seg)
			}
		}
	}
	return pnm, segments, warnings, nil
}

// pnmStart returns the offset of the P6/P5 magic: the first header
// token after any leading whitespace or #-comments (which
// parseBinaryPNM allows but cjpeg's reader does not), or -1.
func pnmStart(data []byte) int {
	i := 0
	for i < len(data) {
		c := data[i]
		if c == '#' {
			for i < len(data) && data[i] != '\n' {
				i++
			}
			continue
		}
		if isSpace(c) {
			i++
			continue
		}
		break
	}
	if i+1 < len(data) && data[i] == 'P' && (data[i+1] == '5' || data[i+1] == '6') &&
		(i+2 >= len(data) || isSpace(data[i+2]) || data[i+2] == '#') {
		return i
	}
	return -1
}

// pngBitDepth returns the IHDR bit depth, or 0 if absent. Layout:
// 8-byte signature, 4-byte length, "IHDR", width, height, bit depth.
func pngBitDepth(data []byte) int {
	if len(data) < 25 || string(data[12:16]) != "IHDR" {
		return 0
	}
	return int(data[24])
}

// isSOFMarker reports whether marker is a start-of-frame marker.
// DHT (0xC4), JPG (0xC8) and DAC (0xCC) sit inside the 0xC0-0xCF
// range but are not start-of-frame markers.
func isSOFMarker(marker byte) bool {
	switch marker {
	case 0xC0, 0xC1, 0xC2, 0xC3, 0xC5, 0xC6, 0xC7, 0xC9, 0xCA, 0xCB, 0xCD, 0xCE, 0xCF:
		return true
	}
	return false
}

// jpegSOFComponents returns the component count of the first JPEG
// start-of-frame segment, or 0 if none is found. Four components
// means a CMYK (or YCCK) JPEG, which we reject before decoding.
func jpegSOFComponents(data []byte) int {
	for i := 2; i+9 < len(data); {
		if data[i] != 0xFF {
			return 0
		}
		marker := data[i+1]
		for marker == 0xFF { // fill bytes before a marker
			i++
			if i+9 >= len(data) {
				return 0
			}
			marker = data[i+1]
		}
		switch {
		case marker == 0xDA: // SOS: scan data begins, no SOF seen.
			return 0
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD9):
			i += 2
			continue
		}
		segLen := int(data[i+2])<<8 | int(data[i+3])
		if segLen < 2 {
			return 0
		}
		if isSOFMarker(marker) {
			return int(data[i+9])
		}
		i += 2 + segLen
	}
	return 0
}

// jpegSOFGeometry is the first start-of-frame segment's geometry: image
// dimensions and MCU grid size in pixels. The grid
// is Hmax*8 by Vmax*8 over the per-component sampling factors for
// two or more components; a single-component (grayscale) image
// always uses an 8x8 grid regardless of its sampling byte, matching
// jpegtran's own workspace sizing.
type jpegSOFGeometry struct {
	width, height int
	mcuW, mcuH    int
}

// jpegSOFInfo parses the first SOF segment of data (see
// jpegSOFGeometry), returning false when none is parseable: no SOF
// segment, a truncated payload, zero dimensions/component count, or
// a zero sampling factor. Payload layout: precision(1), height(2),
// width(2), component count(1), then id/sampling/quantiser triples.
func jpegSOFInfo(data []byte) (jpegSOFGeometry, bool) {
	for _, seg := range scanJPEGSegments(data) {
		if !isSOFMarker(seg.marker) {
			continue
		}
		p := seg.payload
		if len(p) < 6 {
			return jpegSOFGeometry{}, false
		}
		info := jpegSOFGeometry{
			height: int(p[1])<<8 | int(p[2]),
			width:  int(p[3])<<8 | int(p[4]),
			mcuW:   8,
			mcuH:   8,
		}
		components := int(p[5])
		if info.width == 0 || info.height == 0 || components < 1 ||
			len(p) < 6+3*components {
			return jpegSOFGeometry{}, false
		}
		if components >= 2 {
			hMax, vMax := 0, 0
			for c := 0; c < components; c++ {
				s := p[7+3*c] // sampling byte: H<<4 | V
				if int(s>>4) > hMax {
					hMax = int(s >> 4)
				}
				if int(s&0x0F) > vMax {
					vMax = int(s & 0x0F)
				}
			}
			if hMax == 0 || vMax == 0 {
				return jpegSOFGeometry{}, false
			}
			info.mcuW, info.mcuH = hMax*8, vMax*8
		}
		return info, true
	}
	return jpegSOFGeometry{}, false
}

// flattenToPNM serialises img as binary PPM, compositing alpha onto
// bg in sRGB space, or as PGM for grayscale sources without alpha.
// 16-bit channels are downconverted to 8-bit with rounding.
func flattenToPNM(img image.Image, bg [3]byte) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	_, isGray := img.(*image.Gray)
	_, isGray16 := img.(*image.Gray16)
	grayOnly := isGray || isGray16

	channels := 3
	magic := "P6"
	if grayOnly {
		channels, magic = 1, "P5"
	}
	header := fmt.Sprintf("%s\n%d %d\n255\n", magic, w, h)
	out := make([]byte, len(header)+w*h*channels)
	copy(out, header)
	dst := out[len(header):]

	bgR, bgG, bgB := uint32(bg[0]), uint32(bg[1]), uint32(bg[2])
	switch src := img.(type) {
	case *image.Gray:
		for y := 0; y < h; y++ {
			off := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(dst[y*w:y*w+w], src.Pix[off:off+w])
		}
	case *image.YCbCr:
		di := 0
		zeroOrigin := src.Rect.Min.X == 0 && src.Rect.Min.Y == 0 && b.Min.X == 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			yRow := src.Y[src.YOffset(b.Min.X, y):]
			if zeroOrigin && (src.SubsampleRatio == image.YCbCrSubsampleRatio420 || src.SubsampleRatio == image.YCbCrSubsampleRatio422) {
				ci := src.COffset(0, y)
				cbRow, crRow := src.Cb[ci:], src.Cr[ci:]
				for x := 0; x < w; x++ {
					cx := x >> 1
					r, g, bl, _ := color.YCbCr{Y: yRow[x], Cb: cbRow[cx], Cr: crRow[cx]}.RGBA()
					dst[di] = byte((r + 128) / 257)
					dst[di+1] = byte((g + 128) / 257)
					dst[di+2] = byte((bl + 128) / 257)
					di += 3
				}
			} else if src.SubsampleRatio == image.YCbCrSubsampleRatio444 {
				ci := src.COffset(b.Min.X, y)
				cbRow, crRow := src.Cb[ci:], src.Cr[ci:]
				for x := 0; x < w; x++ {
					r, g, bl, _ := color.YCbCr{Y: yRow[x], Cb: cbRow[x], Cr: crRow[x]}.RGBA()
					dst[di] = byte((r + 128) / 257)
					dst[di+1] = byte((g + 128) / 257)
					dst[di+2] = byte((bl + 128) / 257)
					di += 3
				}
			} else {
				for x := 0; x < w; x++ {
					ci := src.COffset(b.Min.X+x, y)
					r, g, bl, _ := color.YCbCr{Y: yRow[x], Cb: src.Cb[ci], Cr: src.Cr[ci]}.RGBA()
					dst[di] = byte((r + 128) / 257)
					dst[di+1] = byte((g + 128) / 257)
					dst[di+2] = byte((bl + 128) / 257)
					di += 3
				}
			}
		}
	case *image.NRGBA:
		di := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			si := src.PixOffset(b.Min.X, y)
			row := src.Pix[si : si+w*4]
			for x := 0; x < len(row); x += 4 {
				a := row[x+3]
				if a == 255 {
					dst[di], dst[di+1], dst[di+2] = row[x], row[x+1], row[x+2]
				} else if a == 0 {
					dst[di], dst[di+1], dst[di+2] = bg[0], bg[1], bg[2]
				} else {
					r, g, bl, a16 := color.NRGBA{R: row[x], G: row[x+1], B: row[x+2], A: a}.RGBA()
					dst[di] = flattenChannel(uint16((r*0xffff)/a16), a16, bgR)
					dst[di+1] = flattenChannel(uint16((g*0xffff)/a16), a16, bgG)
					dst[di+2] = flattenChannel(uint16((bl*0xffff)/a16), a16, bgB)
				}
				di += 3
			}
		}
	case *image.RGBA:
		di := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			si := src.PixOffset(b.Min.X, y)
			row := src.Pix[si : si+w*4]
			for x := 0; x < len(row); x += 4 {
				a := row[x+3]
				if a == 255 {
					dst[di], dst[di+1], dst[di+2] = row[x], row[x+1], row[x+2]
				} else if a == 0 {
					dst[di], dst[di+1], dst[di+2] = bg[0], bg[1], bg[2]
				} else {
					r, g, bl, a16 := color.RGBA{R: row[x], G: row[x+1], B: row[x+2], A: a}.RGBA()
					dst[di] = flattenChannel(uint16((r*0xffff)/a16), a16, bgR)
					dst[di+1] = flattenChannel(uint16((g*0xffff)/a16), a16, bgG)
					dst[di+2] = flattenChannel(uint16((bl*0xffff)/a16), a16, bgB)
				}
				di += 3
			}
		}
	case *image.Paletted:
		pal := make([][3]byte, len(src.Palette))
		for i, pc := range src.Palette {
			c := color.NRGBA64Model.Convert(pc).(color.NRGBA64)
			a16 := uint32(c.A)
			pal[i] = [3]byte{
				flattenChannel(c.R, a16, bgR),
				flattenChannel(c.G, a16, bgG),
				flattenChannel(c.B, a16, bgB),
			}
		}
		di := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			si := src.PixOffset(b.Min.X, y)
			for _, idx := range src.Pix[si : si+w] {
				rgb := pal[idx]
				dst[di], dst[di+1], dst[di+2] = rgb[0], rgb[1], rgb[2]
				di += 3
			}
		}
	default:
		di := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64)
				a := uint32(c.A)
				if grayOnly {
					dst[di] = flattenChannel(c.R, a, bgR)
					di++
				} else {
					dst[di] = flattenChannel(c.R, a, bgR)
					dst[di+1] = flattenChannel(c.G, a, bgG)
					dst[di+2] = flattenChannel(c.B, a, bgB)
					di += 3
				}
			}
		}
	}
	return out
}

// flattenChannel composites one non-premultiplied 16-bit channel
// with the given alpha over an 8-bit background and rounds the
// result down to 8 bits.
func flattenChannel(fg uint16, alpha, bg8 uint32) byte {
	inv := uint32(65535) - alpha
	bg16 := bg8 * 257
	v16 := (uint32(fg)*alpha + bg16*inv + 32767) / 65535
	return byte((v16 + 128) / 257)
}

// canonicalPath resolves p to an absolute path with symlinks
// evaluated where possible. For a path that does not exist yet, the
// parent directory is resolved and the base name appended.
func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	if resolvedDir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(resolvedDir, filepath.Base(abs))
	}
	return abs
}

func samePath(a, b string) bool {
	return canonicalPath(a) == canonicalPath(b)
}

// writeFileAtomic writes data to a temporary file in path's
// directory, chmods it to 0644, syncs and closes it, then renames it
// over path. Unless allowExisting is set, an existing path is refused
// again just before the rename (best effort: it narrows, but does not
// close, the check-then-rename window).
func writeFileAtomic(path string, data []byte, allowExisting bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mozjpeg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once renamed into place
	err = func() error {
		if _, err := tmp.Write(data); err != nil {
			return err
		}
		if err := tmp.Chmod(0644); err != nil {
			return err
		}
		if err := tmp.Sync(); err != nil {
			return err
		}
		return tmp.Close()
	}()
	if err != nil {
		tmp.Close()
		return err
	}
	if !allowExisting {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("refusing to overwrite existing file %s", path)
		}
	}
	return renameReplace(tmpName, path)
}

// renameReplace renames tmp onto dest. Where rename will not
// overwrite an existing destination (Windows), the destination is
// first moved aside and restored if the rename fails.
//
// shortcut: no stdlib atomic replace-existing rename on Windows, so
// the destination is briefly absent there; upgrade to a
// MoveFileEx(REPLACE_EXISTING) call if Windows-native rename lands.
func renameReplace(tmp, dest string) error {
	err := os.Rename(tmp, dest)
	if err == nil {
		return nil
	}
	info, statErr := os.Lstat(dest)
	if statErr != nil || info.IsDir() {
		return err
	}
	backup, err := os.CreateTemp(filepath.Dir(dest), ".mozjpeg-backup-*")
	if err != nil {
		return err
	}
	backupName := backup.Name()
	backup.Close()
	os.Remove(backupName)
	if err := os.Rename(dest, backupName); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Rename(backupName, dest)
		return err
	}
	return os.Remove(backupName)
}

func defaultOutput(input string) string {
	ext := filepath.Ext(input)
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return strings.TrimSuffix(input, ext) + ".mozjpeg.jpg"
	default:
		return strings.TrimSuffix(input, ext) + ".jpg"
	}
}

const maxPixels = 100_000_000

// parseBinaryPNM validates a binary PPM (P6) or PGM (P5) stream and
// returns its dimensions. The raster must be complete; trailing bytes
// are ignored, matching cjpeg's reader. Comments (# to end of line)
// are allowed between header tokens, including after maxval.
func parseBinaryPNM(data []byte) (width, height int, err error) {
	i := 0
	next := func() (string, error) {
		for i < len(data) {
			c := data[i]
			if c == '#' {
				for i < len(data) && data[i] != '\n' {
					i++
				}
				continue
			}
			if isSpace(c) {
				i++
				continue
			}
			break
		}
		if i >= len(data) {
			return "", fmt.Errorf("invalid PPM/PGM: unexpected end of header")
		}
		start := i
		for i < len(data) && !isSpace(data[i]) && data[i] != '#' {
			i++
		}
		return string(data[start:i]), nil
	}

	magic, err := next()
	if err != nil {
		return 0, 0, err
	}
	var channels int
	switch magic {
	case "P6":
		channels = 3
	case "P5":
		channels = 1
	default:
		return 0, 0, fmt.Errorf("invalid PPM/PGM: unsupported magic %q (want binary P6 PPM or P5 PGM)", magic)
	}
	parseNum := func(name string) (int, error) {
		tok, err := next()
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(tok)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid PPM/PGM: bad %s %q", name, tok)
		}
		return n, nil
	}
	if width, err = parseNum("width"); err != nil {
		return 0, 0, err
	}
	if height, err = parseNum("height"); err != nil {
		return 0, 0, err
	}
	maxval, err := parseNum("maxval")
	if err != nil {
		return 0, 0, err
	}
	if maxval > 65535 {
		return 0, 0, fmt.Errorf("invalid PPM/PGM: maxval %d exceeds 65535", maxval)
	}
	if uint64(width)*uint64(height) > maxPixels {
		return 0, 0, fmt.Errorf("invalid PPM/PGM: %dx%d exceeds the 100 megapixel limit", width, height)
	}
	// Exactly one whitespace character separates maxval from the raster;
	// a comment starting right after maxval runs to end of line, which
	// then acts as the separator.
	if i < len(data) && data[i] == '#' {
		for i < len(data) && data[i] != '\n' {
			i++
		}
	}
	if i >= len(data) || !isSpace(data[i]) {
		return 0, 0, fmt.Errorf("invalid PPM/PGM: missing raster separator after maxval")
	}
	i++
	bytesPerSample := 1
	if maxval >= 256 {
		bytesPerSample = 2
	}
	perPixel := int64(channels) * int64(bytesPerSample)
	if int64(width) > math.MaxInt64/perPixel/int64(height) {
		return 0, 0, fmt.Errorf("invalid PPM/PGM: dimensions %dx%d are implausibly large", width, height)
	}
	needed := int64(width) * int64(height) * perPixel
	if int64(len(data)-i) < needed {
		return 0, 0, fmt.Errorf("invalid PPM/PGM: truncated raster: %dx%d needs %d bytes, have %d", width, height, needed, len(data)-i)
	}
	return width, height, nil
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func main() {
	os.Exit(Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, isTTY(os.Stdout)))
}

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
