package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateCPIOArchive(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"file1.txt":        "Hello, World!",
		"subdir/file2.txt": "Test content",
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

	// Create CPIO archive
	var buf bytes.Buffer
	err := CreateCPIOArchive(inputDir, &buf)
	if err != nil {
		t.Fatalf("CreateCPIOArchive failed: %v", err)
	}

	// Verify archive has content
	if buf.Len() == 0 {
		t.Fatal("CPIO archive is empty")
	}

	// Verify it starts with CPIO magic (hex-encoded "070701")
	// The first 6 bytes should be ASCII hex "070701"
	if buf.Len() < 6 {
		t.Fatalf("Archive too small: %d bytes", buf.Len())
	}
	magic := string(buf.Bytes()[:6])
	expectedMagic := "070701"
	if magic != expectedMagic {
		t.Errorf("Invalid CPIO magic: expected %q, got %q", expectedMagic, magic)
	}
}

