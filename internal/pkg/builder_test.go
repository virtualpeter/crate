package pkg

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	// Exercise the Linux writers in the ordinary Mac test run too.
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	outputPath := filepath.Join(tmpDir, "test.pkg")

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"bin/myapp":       "#!/bin/bash\necho 'Hello'",
		"share/data.txt":  "Some data",
		"etc/config.conf": "key=value",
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

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("xar!")) || !bytes.Contains(data, []byte("BOMStore")) || !bytes.Contains(data, []byte(`identifier="com.example.test"`)) {
		t.Fatal("expected a stored XAR with a BOM and the requested package identifier")
	}
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", outputPath).CombinedOutput()
		got := strings.Split(strings.TrimSpace(string(out)), "\n")
		slices.Sort(got)
		want := []string{".", "./bin", "./bin/myapp", "./etc", "./etc/config.conf", "./share", "./share/data.txt"}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("pkgutil --payload-files: %v, got %q, want %q", err, got, want)
		}
	}
}

func TestForcedBOMBackend(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(t.TempDir(), "Bom")
	t.Setenv("CRATE_BOM_BACKEND", "unknown")
	if err := GenerateBOM(root, dest); err == nil {
		t.Fatal("unknown BOM backend silently accepted")
	}
	if runtime.GOOS != "darwin" {
		t.Setenv("CRATE_BOM_BACKEND", "mkbom")
		if err := GenerateBOM(root, dest); err == nil {
			t.Fatal("forced macOS backend silently fell back to Go")
		}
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
