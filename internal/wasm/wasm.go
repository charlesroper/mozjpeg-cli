// Package wasm runs the embedded MozJPEG modules (WASI Preview 1):
// the cjpeg encoder and the jpegtran lossless transformer. Bytes are
// piped in on stdin and the JPEG is read from stdout; no host
// directories are mounted and no network access is enabled (ADR 0003).
package wasm

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/imports/wasi_snapshot_preview1"
	"github.com/samyfodil/wazy/sys"
)

//go:embed cjpeg.wasm
var embedded []byte

//go:embed jpegtran.wasm
var tranEmbedded []byte

// ModuleBytes returns the committed cjpeg.wasm bytes.
func ModuleBytes() []byte { return embedded }

// JpegtranModuleBytes returns the committed jpegtran.wasm bytes.
func JpegtranModuleBytes() []byte { return tranEmbedded }

// Runner holds a compiled module under a guest program name. Safe
// for concurrent use: each run instantiates a fresh module instance.
type Runner struct {
	rt       wazy.Runtime
	compiled wazy.CompiledModule
	cache    wazy.CompilationCache
	prog     string
}

// defaultCacheDir returns the OS user cache directory for compiled
// WASM modules (<UserCacheDir>/mozjpeg/wasm-cache).
func defaultCacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "mozjpeg", "wasm-cache")
}

// NewRunner compiles module bytes under prog (the guest program name
// used for argv0 and in error messages; the injection seam for tests
// and CI-rebuilt modules; there is no public --wasm CLI flag).
func NewRunner(module []byte, prog string) (*Runner, error) {
	return newRunnerWithCacheDir(module, prog, "")
}

// newRunnerWithCacheDir compiles module bytes under prog, persisting
// compiled machine code under cacheDir when non-empty. Any cache setup
// or cache-backed compile error (e.g. read-only directory, full disk,
// or corrupt cache entry) falls back silently to in-memory compilation
// so read-only or sandboxed hosts still run.
func newRunnerWithCacheDir(module []byte, prog, cacheDir string) (*Runner, error) {
	ctx := context.Background()
	cfg := wazy.NewRuntimeConfig()
	var cache wazy.CompilationCache
	if cacheDir != "" {
		if c, err := wazy.NewCompilationCacheWithDir(cacheDir); err == nil {
			cache = c
			cfg = cfg.WithCompilationCache(c)
		}
	}
	rt := wazy.NewRuntimeWithConfig(ctx, cfg)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		_ = rt.Close(ctx)
		if cache != nil {
			_ = cache.Close(ctx)
		}
		return nil, fmt.Errorf("instantiate WASI: %w", err)
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		_ = rt.Close(ctx)
		if cache != nil {
			_ = cache.Close(ctx)
			// Retry once without the disk cache so a read-only cache dir,
			// corrupt entry, or full disk degrades silently to in-memory.
			return newRunnerWithCacheDir(module, prog, "")
		}
		return nil, fmt.Errorf("compile %s module: %w", prog, err)
	}
	return &Runner{rt: rt, compiled: compiled, cache: cache, prog: prog}, nil
}

func (r *Runner) Close() {
	ctx := context.Background()
	_ = r.rt.Close(ctx)
	if r.cache != nil {
		_ = r.cache.Close(ctx)
	}
}

var (
	defaultOnce sync.Once
	defaultR    *Runner
	defaultErr  error
	tranOnce    sync.Once
	tranR       *Runner
	tranErr     error
)

func defaultRunner() (*Runner, error) {
	defaultOnce.Do(func() { defaultR, defaultErr = newRunnerWithCacheDir(embedded, "cjpeg", defaultCacheDir()) })
	return defaultR, defaultErr
}

func defaultTranRunner() (*Runner, error) {
	tranOnce.Do(func() { tranR, tranErr = newRunnerWithCacheDir(tranEmbedded, "jpegtran", defaultCacheDir()) })
	return tranR, tranErr
}

// Encode runs cjpeg once: args are cjpeg switches (without argv0),
// stdin supplies the binary PPM/PGM, and the encoded JPEG is returned.
func Encode(stdin io.Reader, args ...string) ([]byte, error) {
	r, err := defaultRunner()
	if err != nil {
		return nil, err
	}
	return r.Encode(stdin, args...)
}

func (r *Runner) Encode(stdin io.Reader, args ...string) ([]byte, error) {
	return r.Run(stdin, args...)
}

// Transform runs jpegtran once: args are jpegtran switches (without
// argv0), stdin supplies the source JPEG, and the transformed JPEG
// is returned.
func Transform(stdin io.Reader, args ...string) ([]byte, error) {
	r, err := defaultTranRunner()
	if err != nil {
		return nil, err
	}
	return r.Transform(stdin, args...)
}

func (r *Runner) Transform(stdin io.Reader, args ...string) ([]byte, error) {
	return r.Run(stdin, args...)
}

// Run executes the runner's module once over WASI stdin/stdout/stderr
// and validates that the output carries JPEG SOI/EOI markers.
func (r *Runner) Run(stdin io.Reader, args ...string) ([]byte, error) {
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	cfg := wazy.NewModuleConfig().
		WithName("").
		WithStdin(stdin).
		WithStdout(&stdout).
		WithStderr(&stderr).
		WithArgs(append([]string{r.prog}, args...)...)
	mod, err := r.rt.InstantiateModule(ctx, r.compiled, cfg)
	if mod != nil {
		defer mod.Close(ctx)
	}
	if err != nil {
		var exitErr *sys.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%s exited with exit code %d: %s", r.prog, exitErr.ExitCode(), strings.TrimSpace(stderr.String()))
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	out := stdout.Bytes()
	if len(out) < 4 || out[0] != 0xFF || out[1] != 0xD8 || out[len(out)-2] != 0xFF || out[len(out)-1] != 0xD9 {
		return nil, fmt.Errorf("%s output is not a JPEG (missing SOI/EOI markers), stderr: %s", r.prog, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
