package pkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratePackageInfo(t *testing.T) {
	tmpDir := t.TempDir()
	outputPath := filepath.Join(tmpDir, "PackageInfo")

	err := GeneratePackageInfo(outputPath, "com.example.test", "1.0.0", "/usr/local", 10, 1024, false)
	if err != nil {
		t.Fatalf("GeneratePackageInfo failed: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Fatal("PackageInfo file was not created")
	}

	// Read and verify content
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read PackageInfo file: %v", err)
	}

	contentStr := string(content)
	if len(contentStr) == 0 {
		t.Fatal("PackageInfo file is empty")
	}

	// Check for expected XML elements
	expectedElements := []string{
		"com.example.test",
		"1.0.0",
		"/usr/local",
		"10",
		"1024",
		"pkg-info",
		"payload",
	}

	for _, elem := range expectedElements {
		if !strings.Contains(contentStr, elem) {
			t.Errorf("PackageInfo should contain '%s'", elem)
		}
	}
}

