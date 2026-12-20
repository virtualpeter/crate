//go:build !unix

package cmd

import (
	"runtime"
	"time"
)

// processUsage falls back to the memory the Go runtime obtained.
func processUsage() (peak uint64, cpu time.Duration, ok bool) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys, 0, false
}
