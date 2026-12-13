// Command mozjpeg encodes images to JPEG with MozJPEG.
// In this tracer slice only binary PPM (P6) and PGM (P5) inputs are
// accepted; PNG/JPEG decoding arrives in a later ticket.
package main

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"github.com/charlesroper/mozjpeg-cli/internal/wasm"
)

const usageText = `Usage: mozjpeg [flags] <input>

Encode a binary PPM (P6) or PGM (P5) image to JPEG using MozJPEG.

Input "-" reads from stdin; with no --output the JPEG is written to stdout.
`

// Run is the testable CLI entrypoint. Exit codes: 0 success,
// 1 usage error, 2 I/O, validation or encode error.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, isTTY bool) int {
	fs := pflag.NewFlagSet("mozjpeg", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SortFlags = false
	quality := fs.IntP("quality", "q", 85, "JPEG quality (1-100)")
	output := fs.StringP("output", "o", "", "output JPEG path ('-' for stdout); default: input name with .jpg extension, or stdout for '-' input")
	force := fs.Bool("force", false, "overwrite an existing output file")
	help := fs.BoolP("help", "h", false, "show help")
	fs.Usage = func() {}

	usage := func(w io.Writer) {
		fmt.Fprint(w, usageText)
		var b bytes.Buffer
		fs.SetOutput(&b)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
		fmt.Fprint(w, b.String())
	}

	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: %v\n", err)
		usage(stderr)
		return 1
	}
	if *help {
		usage(stdout)
		return 0
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(stderr, "mozjpeg: expected exactly one input file\n")
		usage(stderr)
		return 1
	}
	if *quality < 1 || *quality > 100 {
		fmt.Fprintf(stderr, "mozjpeg: quality must be between 1 and 100, got %d\n", *quality)
		return 1
	}

	input := fs.Arg(0)
	var data []byte
	var err error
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

	toStdout := *output == "-" || (*output == "" && input == "-")
	if toStdout && isTTY {
		fmt.Fprintln(stderr, "mozjpeg: refusing to write binary JPEG to a terminal; use -o <file> or redirect stdout")
		return 1
	}

	outPath := *output
	if outPath == "" && !toStdout {
		outPath = defaultOutput(input)
	}
	if !toStdout && !*force {
		if _, err := os.Stat(outPath); err == nil {
			fmt.Fprintf(stderr, "mozjpeg: refusing to overwrite existing file %s (use --force or a different --output)\n", outPath)
			return 2
		}
	}

	if _, _, err := parseBinaryPNM(data); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: %v\n", err)
		return 2
	}

	jpeg, err := wasm.Encode(bytes.NewReader(data), "-quality", strconv.Itoa(*quality))
	if err != nil {
		fmt.Fprintf(stderr, "mozjpeg: encode: %v\n", err)
		return 2
	}

	if toStdout {
		if _, err := stdout.Write(jpeg); err != nil {
			fmt.Fprintf(stderr, "mozjpeg: write stdout: %v\n", err)
			return 2
		}
		return 0
	}

	// shortcut: plain write for this tracer slice; atomic temp-file+rename lands with the full CLI contract (#5).
	if err := os.WriteFile(outPath, jpeg, 0644); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: write %s: %v\n", outPath, err)
		return 2
	}
	return 0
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
