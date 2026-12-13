// Package wasm runs the embedded MozJPEG cjpeg module (WASI Preview 1)
// in-process through wazero. Pixels are piped in on stdin as binary
// PPM/PGM and the JPEG is read from stdout; no host directories are
// mounted and no network access is enabled (ADR 0003).
package wasm

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

//go:embed cjpeg.wasm
var embedded []byte

// ModuleBytes returns the committed cjpeg.wasm bytes.
func ModuleBytes() []byte { return embedded }

// Runner holds a compiled cjpeg module. Safe for concurrent use:
// each Encode instantiates a fresh module instance.
type Runner struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
}

// NewRunner compiles module bytes (the injection seam for tests and
// CI-rebuilt modules; there is no public --wasm CLI flag).
func NewRunner(module []byte) (*Runner, error) {
	ctx := context.Background()
	rt := wazero.NewRuntime(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("instantiate WASI: %w", err)
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("compile cjpeg module: %w", err)
	}
	return &Runner{rt: rt, compiled: compiled}, nil
}

func (r *Runner) Close() { _ = r.rt.Close(context.Background()) }

var (
	defaultOnce sync.Once
	defaultR    *Runner
	defaultErr  error
)

func defaultRunner() (*Runner, error) {
	defaultOnce.Do(func() { defaultR, defaultErr = NewRunner(embedded) })
	return defaultR, defaultErr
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
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	cfg := wazero.NewModuleConfig().
		WithName("").
		WithStdin(stdin).
		WithStdout(&stdout).
		WithStderr(&stderr).
		WithArgs(append([]string{"cjpeg"}, args...)...)
	mod, err := r.rt.InstantiateModule(ctx, r.compiled, cfg)
	if mod != nil {
		defer mod.Close(ctx)
	}
	if err != nil {
		var exitErr *sys.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("cjpeg exited with exit code %d: %s", exitErr.ExitCode(), strings.TrimSpace(stderr.String()))
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	out := stdout.Bytes()
	if len(out) < 4 || out[0] != 0xFF || out[1] != 0xD8 || out[len(out)-2] != 0xFF || out[len(out)-1] != 0xD9 {
		return nil, fmt.Errorf("cjpeg output is not a JPEG (missing SOI/EOI markers), stderr: %s", strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
