package pkg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateBOM(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	outputPath := filepath.Join(tmpDir, "Bom")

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

	// Generate BOM
	err := GenerateBOM(inputDir, outputPath)
	if err != nil {
		t.Fatalf("GenerateBOM failed: %v", err)
	}

	// Verify output file exists
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Fatal("BOM file was not created")
	}

	// Verify file has content
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("Failed to stat BOM file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("BOM file is empty")
	}
}

