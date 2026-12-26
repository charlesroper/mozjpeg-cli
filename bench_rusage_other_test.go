//go:build !unix

package main

import "os"

func peakRSSBytes(*os.ProcessState) int64 { return 0 }
