package pkg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuild(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	outputPath := filepath.Join(tmpDir, "test.pkg")

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"bin/myapp":        "#!/bin/bash\necho 'Hello'",
		"share/data.txt":   "Some data",
		"etc/config.conf":  "key=value",
	}

	for relPath, content := range testFiles {
		fullPath := filepath.Join(inputDir, relPath)
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create subdirectory: %v", err)
		}
		mode := os.FileMode(0644)
		if relPath == "bin/myapp" {
			mode = 0755 // Executable
		}
		if err := os.WriteFile(fullPath, []byte(content), mode); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
	}

	config := BuildConfig{
		InputDir:        inputDir,
		OutputPath:      outputPath,
		Identifier:      "com.example.test",
		Version:         "1.0.0",
		InstallLocation: "/usr/local",
	}

	// Build package
	err := Build(config)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Verify output file exists
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Fatal("Package file was not created")
	}

	// Verify file has content
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("Failed to stat package file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("Package file is empty")
	}

	// Verify it's a reasonable size (should be > 1KB for our test files)
	if info.Size() < 1024 {
		t.Errorf("Package file seems too small: %d bytes", info.Size())
	}
}

func TestCopyDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "src")
	dstDir := filepath.Join(tmpDir, "dst")

	// Create source directory with files
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	testFile := filepath.Join(srcDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("test content"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Copy directory
	if err := copyDirectory(srcDir, dstDir); err != nil {
		t.Fatalf("copyDirectory failed: %v", err)
	}

	// Verify destination exists
	copiedFile := filepath.Join(dstDir, "test.txt")
	if _, err := os.Stat(copiedFile); os.IsNotExist(err) {
		t.Fatal("File was not copied")
	}

	// Verify content
	content, err := os.ReadFile(copiedFile)
	if err != nil {
		t.Fatalf("Failed to read copied file: %v", err)
	}
	if string(content) != "test content" {
		t.Errorf("Content mismatch: expected 'test content', got '%s'", string(content))
	}
}

