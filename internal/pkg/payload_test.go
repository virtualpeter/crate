package pkg

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreatePayload(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	outputPath := filepath.Join(tmpDir, "Payload")

	testFiles := map[string]string{
		"file1.txt":        "Hello, World!",
		"subdir/file2.txt": strings.Repeat("a", 4096),
	}
	for relPath, content := range testFiles {
		fullPath := filepath.Join(inputDir, relPath)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	numFiles, err := CreatePayload(inputDir, outputPath)
	if err != nil {
		t.Fatalf("CreatePayload failed: %v", err)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("070707")) || !bytes.Contains(raw, []byte("TRAILER!!!\x00")) {
		t.Fatal("expected an odc archive with trailer")
	}
	if want := len(testFiles) + 2; numFiles != want { // "." and "./subdir"
		t.Errorf("expected %d entries, got %d", want, numFiles)
	}
}

func TestInstallKBytes(t *testing.T) {
	root := t.TempDir()
	dirSize := func(path string) int64 {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	for name, size := range map[string]int{"a": 1, "b": 513, "c": 4097, "empty": 0} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(root, "c"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(strings.Repeat("x", 600), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	rootSize := dirSize(root)
	blocks := (rootSize+511)/512 + 1 + 2 + 9 + 0 + 2 // hard link counted once
	if got, err := InstallKBytes(root, false); err != nil || got != blocks/2 {
		t.Errorf("--root estimate: got %d, %v; want %d", got, err, blocks/2)
	}
	total := int64(1 + 513 + 4097 + 600)
	if got, err := InstallKBytes(root, true); err != nil || got != total/1024 {
		t.Errorf("--component estimate: got %d, %v; want %d", got, err, total/1024)
	}
}
