package pkg

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/virtualpeter/c1p0"
	"github.com/virtualpeter/gobom"
)

// The streamed payload and BOM must equal those written from a staged copy.
func TestManifestMatchesStagedTree(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	src := t.TempDir()
	for name, data := range map[string]string{
		"bin/tool": "#!/bin/sh\n", "share/a b": strings.Repeat("data ", 1000), "share/empty": "",
		".DS_Store": "x", ".git/HEAD": "ref", "z": "last",
	} {
		must(os.MkdirAll(filepath.Join(src, filepath.Dir(name)), 0755))
		must(os.WriteFile(filepath.Join(src, name), []byte(data), 0644))
	}
	must(os.Chmod(filepath.Join(src, "bin/tool"), 0755|os.ModeSetuid))
	must(os.Link(filepath.Join(src, "bin/tool"), filepath.Join(src, "share/tool")))
	must(os.Symlink("../bin/tool", filepath.Join(src, "share/link")))
	must(os.Mkdir(filepath.Join(src, "share/dir"), 0700))
	stamp := time.Date(2022, 3, 4, 5, 6, 7, 0, time.UTC)
	must(os.Chtimes(filepath.Join(src, "share"), stamp, stamp))

	m, err := scanDirectory(src, true)
	must(err)
	var gz bytes.Buffer
	must(m.writePayload(&gz, true))
	entries, err := m.bomEntries()
	must(err)
	streamedBOM := filepath.Join(t.TempDir(), "Bom")
	must(gobom.WriteEntries(streamedBOM, entries))

	staged := filepath.Join(t.TempDir(), "staged")
	must(m.stage(staged))
	t.Cleanup(func() { removeStaging(staged) })
	var want bytes.Buffer
	count, _, err := c1p0.CreatePackageArchive(staged, &want)
	must(err)
	stagedBOM := filepath.Join(t.TempDir(), "Bom")
	must(gobom.WritePackageBOM(staged, stagedBOM))

	r, err := gzip.NewReader(&gz)
	must(err)
	got, err := io.ReadAll(r)
	must(err)
	if count != m.numberOfFiles() || !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("streamed CPIO (%d entries) differs from the staged tree's (%d)", m.numberOfFiles(), count)
	}
	a, err := os.ReadFile(streamedBOM)
	must(err)
	b, err := os.ReadFile(stagedBOM)
	must(err)
	if !bytes.Equal(a, b) {
		t.Fatal("streamed BOM differs from the staged tree's")
	}
	if strings.Contains(string(got), ".git") || strings.Contains(string(got), ".DS_Store") {
		t.Fatal("excluded entries were archived")
	}
}

func TestManifestRejectsChangedSource(t *testing.T) {
	for name, change := range map[string]func(path string) error{
		"size": func(path string) error { return os.WriteFile(path, []byte("longer contents"), 0644) },
		"time": func(path string) error { return os.Chtimes(path, time.Now(), time.Unix(1, 0)) },
		"replaced": func(path string) error {
			return errors.Join(os.Remove(path), os.WriteFile(path, []byte("contents"), 0644))
		},
		"removed": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			src := t.TempDir()
			path := filepath.Join(src, "file")
			if err := os.WriteFile(path, []byte("contents"), 0644); err != nil {
				t.Fatal(err)
			}
			m, err := scanDirectory(src, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if err := m.writePayload(io.Discard, true); err == nil {
				t.Fatal("archived a file that changed after the scan")
			}
		})
	}
}

func TestScanBinarySyntheticDirs(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(binary, []byte("x"), 0755); err != nil {
		t.Fatal(err)
	}
	m, err := scanBinary(binary, "libexec/acme/tool")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range m.nodes {
		names = append(names, n.name)
	}
	if strings.Join(names, " ") != ". ./libexec ./libexec/acme ./libexec/acme/tool" {
		t.Fatalf("unexpected tree %q", names)
	}
	// Each synthetic directory holds one entry: 96 bytes, one 512-byte block.
	if got := m.installKBytes(); got != 2 {
		t.Fatalf("installKBytes = %d, want 2", got)
	}
	if _, err := scanBinary(binary, "../escape"); err == nil {
		t.Fatal("accepted a binary path outside the payload")
	}
}
