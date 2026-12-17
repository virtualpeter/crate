package gobom

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGenerate(t *testing.T) {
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
	err := Generate(inputDir, outputPath)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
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

// TestCompareWithMkBOM compares our BOM with macOS mkbom tool output
// This test only runs on macOS where mkbom is available
func TestCompareWithMkBOM(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping mkbom comparison test on non-macOS platform")
	}

	// Check if mkbom is available
	if _, err := findMkBOMForTest(); err != nil {
		t.Skip("mkbom command not found, skipping comparison test")
	}

	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	ourBomPath := filepath.Join(tmpDir, "our.bom")
	referenceBomPath := filepath.Join(tmpDir, "reference.bom")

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

	// Create our BOM using pure Go implementation
	err := Generate(inputDir, ourBomPath)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Create reference BOM using macOS mkbom
	mkbomPath, err := findMkBOMForTest()
	if err != nil {
		t.Skip("mkbom not found, skipping comparison test")
	}
	cmd := exec.Command(mkbomPath, inputDir, referenceBomPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to create reference BOM with mkbom: %v\nOutput: %s", err, string(output))
	}

	// Read both BOM files
	ourData, err := os.ReadFile(ourBomPath)
	if err != nil {
		t.Fatalf("Failed to read our BOM: %v", err)
	}

	referenceData, err := os.ReadFile(referenceBomPath)
	if err != nil {
		t.Fatalf("Failed to read reference BOM: %v", err)
	}

	// Compare basic properties
	t.Logf("Our BOM size: %d bytes", len(ourData))
	t.Logf("Reference BOM size: %d bytes", len(referenceData))

	// Both should start with BOM magic
	if len(ourData) < 8 || string(ourData[:8]) != "BOMStore" {
		t.Error("Our BOM does not start with BOMStore magic")
	}
	if len(referenceData) < 8 || string(referenceData[:8]) != "BOMStore" {
		t.Error("Reference BOM does not start with BOMStore magic")
	}

	// Compare first 100 bytes for structure similarity
	compareBytes := 100
	if len(ourData) < compareBytes {
		compareBytes = len(ourData)
	}
	if len(referenceData) < compareBytes {
		compareBytes = len(referenceData)
	}

	if bytes.Equal(ourData[:compareBytes], referenceData[:compareBytes]) {
		t.Logf("First %d bytes match", compareBytes)
	} else {
		t.Logf("First %d bytes differ (storage layout may vary)", compareBytes)
		// Show hex dump of first bytes for comparison
		t.Logf("Our BOM (first 50 bytes): %x", ourData[:50])
		t.Logf("Reference BOM (first 50 bytes): %x", referenceData[:50])
	}

	// Try to use lsbom to list contents (if available)
	ourListing, err := extractBOMListing(ourBomPath)
	if err != nil {
		t.Fatalf("Could not extract our BOM listing: %v", err)
	} else {
		t.Logf("Our BOM contains: %d entries", len(ourListing))
		for i, entry := range ourListing {
			if i < 5 { // Show first 5 entries
				t.Logf("  Our: %s", entry)
			}
		}
	}

	referenceListing, err := extractBOMListing(referenceBomPath)
	if err != nil {
		t.Fatalf("Could not extract reference BOM listing: %v", err)
	} else {
		t.Logf("Reference BOM contains: %d entries", len(referenceListing))
		for i, entry := range referenceListing {
			if i < 5 { // Show first 5 entries
				t.Logf("  Reference: %s", entry)
			}
		}
	}

	if len(ourListing) != len(referenceListing) {
		t.Fatalf("got %d entries, want %d", len(ourListing), len(referenceListing))
	}
}

// extractBOMListing extracts the file listing from a BOM file using lsbom command
func extractBOMListing(bomPath string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "lsbom", bomPath)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	var result []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			result = append(result, line)
		}
	}
	return result, nil
}

// TestMacOSBOMCompatibility tests that our BOMs can be read by macOS lsbom tool
func TestMacOSBOMCompatibility(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping macOS BOM compatibility test on non-macOS platform")
	}

	// Check if lsbom is available
	if _, err := exec.LookPath("lsbom"); err != nil {
		t.Skip("lsbom command not found, skipping compatibility test")
	}

	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	bomPath := filepath.Join(tmpDir, "test.bom")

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

	// Create our BOM using pure Go implementation
	err := Generate(inputDir, bomPath)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Try to list it with macOS lsbom
	cmd := exec.Command("lsbom", bomPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("macOS lsbom failed: %v\n%s", err, output)
	}

	// Verify output contains expected files
	outputStr := string(output)
	if !strings.Contains(outputStr, "file1.txt") || !strings.Contains(outputStr, "file2.txt") {
		t.Fatalf("BOM listing is missing files:\n%s", outputStr)
	}

	t.Logf("macOS lsbom successfully read our BOM:\n%s", outputStr)
}

// TestPureGoBOM tests that the Generate function creates valid BOMs using pure Go
func TestPureGoBOM(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	bomPath := filepath.Join(tmpDir, "test.bom")

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"file1.txt": "Hello, World!",
	}

	for relPath, content := range testFiles {
		fullPath := filepath.Join(inputDir, relPath)
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
	}

	// Generate BOM using pure Go implementation
	err := Generate(inputDir, bomPath)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Verify BOM file exists and has content
	info, err := os.Stat(bomPath)
	if err != nil {
		t.Fatalf("Failed to stat BOM file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("BOM file is empty")
	}

	// Verify it starts with BOM magic
	data, err := os.ReadFile(bomPath)
	if err != nil {
		t.Fatalf("Failed to read BOM file: %v", err)
	}
	if len(data) < 8 || string(data[:8]) != "BOMStore" {
		t.Error("BOM file does not start with BOMStore magic")
	}

	// Verify it can be read by lsbom (if available on macOS)
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("lsbom"); err == nil {
			cmd := exec.Command("lsbom", bomPath)
			output, err := cmd.Output()
			if err != nil {
				t.Fatalf("lsbom failed to read BOM: %v\nOutput: %s", err, string(output))
			} else {
				t.Logf("BOM created with pure Go and verified with lsbom:\n%s", string(output))
			}
		}
	}
}
