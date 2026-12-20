//go:build unix

package cmd

import (
	"runtime"
	"syscall"
	"time"
)

// processUsage returns the process's peak resident memory and CPU time.
func processUsage() (peak uint64, cpu time.Duration, ok bool) {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0, 0, false
	}
	peak = uint64(ru.Maxrss)
	if runtime.GOOS != "darwin" {
		peak *= 1024 // Linux and the BSDs report kilobytes
	}
	cpu = time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
	return peak, cpu, true
}
