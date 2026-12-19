//go:build darwin || linux

package xardoz_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/virtualpeter/xardoz"
)

func TestRejectFIFO(t *testing.T) {
	dir, _ := stage(t)
	src := filepath.Join(dir, "Payload")
	must(t, os.Remove(src))
	must(t, syscall.Mkfifo(src, 0600))
	output := filepath.Join(t.TempDir(), "test.pkg")
	if err := xardoz.Create(dir, output); err == nil {
		t.Fatal("accepted a FIFO as Payload")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("failed build left output: %v", err)
	}
}
