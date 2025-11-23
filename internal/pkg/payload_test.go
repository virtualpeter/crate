package pkg

import (
	"os"
	"path/filepath"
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

	// Create payload
	numFiles, sizeKB, err := CreatePayload(inputDir, outputPath)
	if err != nil {
		t.Fatalf("CreatePayload failed: %v", err)
	}

	// Verify output file exists
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Fatal("Payload file was not created")
	}

	// Verify file count
	expectedFiles := len(testFiles)
	if numFiles != expectedFiles {
		t.Errorf("Expected %d files, got %d", expectedFiles, numFiles)
	}

	// Verify size is reasonable (should be > 0)
	if sizeKB < 0 {
		t.Errorf("Size should be non-negative, got %d", sizeKB)
	}
}

