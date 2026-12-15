package main

import (
	"fmt"
	"testing"
)

// On Android, the Bionic linker (or Termux's exec hook) launches a
// PIE binary with an extra leading argv entry: the linker path, or
// a duplicated program path. fixAndroidArgv removes it so flag
// parsing sees the user arguments only.
func TestFixAndroidArgv(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"normal launch", []string{"/x/mozjpeg", "-q", "85", "in.png"}, []string{"/x/mozjpeg", "-q", "85", "in.png"}},
		{"duplicated program path", []string{"/x/mozjpeg", "/x/mozjpeg", "in.png"}, []string{"/x/mozjpeg", "in.png"}},
		{"linker argv0", []string{"/system/bin/linker64", "/x/mozjpeg", "in.png"}, []string{"/x/mozjpeg", "in.png"}},
		{"no args", []string{"/x/mozjpeg"}, []string{"/x/mozjpeg"}},
		{"empty", []string{}, []string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := fixAndroidArgv(c.in)
			if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", c.want) {
				t.Fatalf("fixAndroidArgv(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
