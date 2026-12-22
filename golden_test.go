package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateGolden regenerates the golden hashes in testdata/. Use it
// only for intentional MozJPEG/wazero upgrades that change output
// bytes:
//
//	go test -run TestGolden -update .
var updateGolden = flag.Bool("update", false, "update testdata/golden-32x32-q85.sha256 and testdata/golden-tran-progressive.sha256 (intentional output changes only)")

// TestGolden32x32Q85 locks encoder output determinism: a fixed
// 32x32 fixture encoded at quality 85 (defaults otherwise) must
// hash to the recorded SHA-256.
func TestGolden32x32Q85(t *testing.T) {
	in := ppmBinary("P6", 32, 32, rgbPix(32, 32))
	var stdout, stderr bytes.Buffer
	code := Run([]string{"-q", "85", "-"}, bytes.NewReader(in), &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("Run code = %d, stderr = %q", code, stderr.String())
	}
	if w, h := decodeDims(t, stdout.Bytes()); w != 32 || h != 32 {
		t.Fatalf("dimensions = %dx%d, want 32x32", w, h)
	}
	sum := sha256.Sum256(stdout.Bytes())
	got := hex.EncodeToString(sum[:])
	path := filepath.Join("testdata", "golden-32x32-q85.sha256")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Logf("updated %s to %s", path, got)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(data))
	if got != want {
		t.Fatalf("golden SHA-256 mismatch:\n got %s\nwant %s\noutput changed; if this MozJPEG/wazero change is intentional, regenerate with: go test -run TestGolden32x32Q85 -update .", got, want)
	}
}

// TestGoldenTranProgressive locks tran output determinism: the same
// fixed 32x32 baseline fixture re-packed with tran --progressive
// must hash to the recorded SHA-256.
func TestGoldenTranProgressive(t *testing.T) {
	in := ppmBinary("P6", 32, 32, rgbPix(32, 32))
	base, code, errStr := runCLI(t, []string{"-", "--baseline"}, in)
	if code != 0 {
		t.Fatalf("encode baseline fixture: code = %d, stderr = %q", code, errStr)
	}
	out, code, errStr := runCLI(t, []string{"tran", "--progressive", "-"}, base)
	if code != 0 {
		t.Fatalf("tran --progressive: code = %d, stderr = %q", code, errStr)
	}
	if w, h := decodeDims(t, out); w != 32 || h != 32 {
		t.Fatalf("dimensions = %dx%d, want 32x32", w, h)
	}
	if sof := parseSOF(t, out); sof.marker != 0xC2 {
		t.Fatalf("SOF marker = FF%02X, want FFC2 (progressive)", sof.marker)
	}
	sum := sha256.Sum256(out)
	got := hex.EncodeToString(sum[:])
	path := filepath.Join("testdata", "golden-tran-progressive.sha256")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Logf("updated %s to %s", path, got)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(data))
	if got != want {
		t.Fatalf("golden SHA-256 mismatch:\n got %s\nwant %s\ntran output changed; if this MozJPEG/wazero change is intentional, regenerate with: go test -run TestGoldenTranProgressive -update .", got, want)
	}
}
