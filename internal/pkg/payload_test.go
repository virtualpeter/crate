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

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"file1.txt":        "Hello, World!",
		"subdir/file2.txt": strings.Repeat("a", 4096),
	}

	for relPath, content := range testFiles {
		fullPath := filepath.Join(inputDir, relPath)
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create subdirectory: %v", err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
	}

	// Create payload
	numFiles, sizeKB, err := CreatePayload(inputDir, outputPath)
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

	expectedFiles := len(testFiles) + 2 // "." and "./subdir"
	if numFiles != expectedFiles {
		t.Errorf("Expected %d files, got %d", expectedFiles, numFiles)
	}

	if sizeKB != 4 || sizeKB != int64(len(raw)/1024) {
		t.Errorf("expected 4 uncompressed KiB, got %d for %d bytes", sizeKB, len(raw))
	}
}
