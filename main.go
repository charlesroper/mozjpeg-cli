// Command mozjpeg encodes images to JPEG with MozJPEG.
// In this slice only binary PPM (P6) and PGM (P5) inputs are
// accepted; PNG/JPEG decoding arrives in a later ticket.
//
// Layout deviation (PLAN.md §Architecture; AGENTS.md requires naming
// the owning ticket): the plan puts parsing in cmd/mozjpeg and logic
// in internal/cli, but the root package-main layout from #4 is
// retained through #5; extraction to the planned packages is deferred.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

Encode a binary PPM (P6) or PGM (P5) image to JPEG using MozJPEG.

Input "-" reads from stdin; with no --output the JPEG is written to stdout.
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

func versionText() string {
	v := version
	if v == "" {
		v = "(devel)"
	}
	wazeroVersion := "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/tetratelabs/wazero" {
				wazeroVersion = dep.Version
			}
		}
	}
	sum := sha256.Sum256(wasm.ModuleBytes())
	return fmt.Sprintf("mozjpeg %s\nMozJPEG version %s\nwazero version %s\ncjpeg.wasm sha256 %s\nGo %s\nOS/arch %s/%s\n",
		v, mozJPEGVersion, wazeroVersion, hex.EncodeToString(sum[:]), runtime.Version(), runtime.GOOS, runtime.GOARCH)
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

// Run is the testable CLI entrypoint. Exit codes: 0 success,
// 1 usage error, 2 I/O, validation or encode error.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, isTTY bool) int {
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

	if _, _, err := parseBinaryPNM(data); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: %v\n", err)
		return 2
	}

	jpeg, err := wasm.Encode(bytes.NewReader(data), cjpegArgs(opts)...)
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

	if err := writeFileAtomic(outPath, jpeg, opts.force); err != nil {
		fmt.Fprintf(stderr, "mozjpeg: write %s: %v\n", outPath, err)
		return 2
	}
	return 0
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
