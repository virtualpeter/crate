package pkg

import (
	"fmt"
	"os"
	"sync"
	"time"
)

var (
	traceMu   sync.Mutex
	tracing   bool
	traceHost string
)

// SetTrace enables or disables verbose operation logs on stderr.
func SetTrace(on bool) {
	traceMu.Lock()
	tracing = on
	traceMu.Unlock()
}

// Tracing reports whether -trace is on.
func Tracing() bool {
	traceMu.Lock()
	defer traceMu.Unlock()
	return tracing
}

// Tracef writes one syslog-style line to stderr when tracing is enabled.
func Tracef(format string, args ...any) {
	if !Tracing() {
		return
	}
	traceMu.Lock()
	defer traceMu.Unlock()
	fmt.Fprintf(os.Stderr, "%s %s crate[%d]: %s\n",
		time.Now().Format(time.RFC3339Nano),
		traceHostname(),
		os.Getpid(),
		fmt.Sprintf(format, args...))
}

func traceHostname() string {
	if traceHost != "" {
		return traceHost
	}
	h, err := os.Hostname()
	if err != nil || h == "" {
		h = "localhost"
	}
	traceHost = h
	return h
}
