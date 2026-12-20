package cmd

import (
	"crate/internal/pkg"
	"fmt"
	"io"
	"time"
)

// size formats a byte count in decimal units, as Finder does.
func size(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, exp := float64(n), 0
	for ; v >= unit && exp < 4; exp++ {
		v /= unit
	}
	return fmt.Sprintf("%.1f %cB", v, "kMGT"[exp-1])
}

func memory(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, exp := float64(n), 0
	for ; v >= unit && exp < 4; exp++ {
		v /= unit
	}
	return fmt.Sprintf("%.1f %ciB", v, "KMGT"[exp-1])
}

func duration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}

// printStats writes the summary of a finished build.
func printStats(w io.Writer, s pkg.BuildStats) {
	fmt.Fprintf(w, "\nBuild statistics:\n")
	fmt.Fprintf(w, "  Package      %s\n", size(s.OutputBytes))
	payload := fmt.Sprintf("  Payload      %s (%s", size(s.PayloadBytes), s.Compression)
	if s.ContentBytes > 0 {
		payload += fmt.Sprintf(", %.1f%% of %s of file data", 100*float64(s.PayloadBytes)/float64(s.ContentBytes), size(s.ContentBytes))
	}
	fmt.Fprintf(w, "%s)\n", payload)
	fmt.Fprintf(w, "  Entries      %d\n", s.Entries)
	fmt.Fprintf(w, "  Time         %s\n", duration(s.Elapsed))
	peak, cpu, ok := processUsage()
	if cpu > 0 && s.Elapsed > 0 {
		fmt.Fprintf(w, "  CPU time     %s (%.1f cores on average)\n", duration(cpu), cpu.Seconds()/s.Elapsed.Seconds())
	}
	label := "Peak memory"
	if !ok {
		label = "Memory"
	}
	fmt.Fprintf(w, "  %-12s %s\n", label, memory(peak))
}
