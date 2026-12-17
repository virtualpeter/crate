package c1p0

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCreateArchive(t *testing.T) {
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
	err := CreateArchive(inputDir, &buf)
	if err != nil {
		t.Fatalf("CreateArchive failed: %v", err)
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

// TestCompareWithMacOSCPIO compares our CPIO archive with macOS cpio tool output
// This test only runs on macOS where cpio is available
func TestCompareWithMacOSCPIO(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping macOS cpio comparison test on non-macOS platform")
	}

	// Check if cpio is available
	if _, err := exec.LookPath("cpio"); err != nil {
		t.Skip("cpio command not found, skipping comparison test")
	}

	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	ourArchivePath := filepath.Join(tmpDir, "our.cpio")
	referenceArchivePath := filepath.Join(tmpDir, "reference.cpio")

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

	// Create our CPIO archive
	ourFile, err := os.Create(ourArchivePath)
	if err != nil {
		t.Fatalf("Failed to create our archive file: %v", err)
	}
	err = CreateArchive(inputDir, ourFile)
	ourFile.Close()
	if err != nil {
		t.Fatalf("CreateArchive failed: %v", err)
	}

	// Create reference archive using macOS cpio
	cmd := exec.Command("sh", "-c", "cd '"+inputDir+"' && find . -print | cpio -o --format=newc > '"+referenceArchivePath+"'")
	if err := cmd.Run(); err != nil {
		t.Fatalf("Failed to create reference archive with cpio: %v", err)
	}

	// Read both archives
	ourData, err := os.ReadFile(ourArchivePath)
	if err != nil {
		t.Fatalf("Failed to read our archive: %v", err)
	}

	referenceData, err := os.ReadFile(referenceArchivePath)
	if err != nil {
		t.Fatalf("Failed to read reference archive: %v", err)
	}

	// Compare basic properties
	t.Logf("Our archive size: %d bytes", len(ourData))
	t.Logf("Reference archive size: %d bytes", len(referenceData))

	// Both should start with CPIO magic
	if len(ourData) < 6 || string(ourData[:6]) != "070701" {
		t.Error("Our archive does not start with CPIO magic")
	}
	if len(referenceData) < 6 || string(referenceData[:6]) != "070701" {
		t.Error("Reference archive does not start with CPIO magic")
	}

	// Extract and compare file listings
	ourListing, err := extractCPIOListing(ourArchivePath)
	if err != nil {
		t.Logf("Could not extract our archive listing: %v", err)
	} else {
		t.Logf("Our archive contains: %s", strings.Join(ourListing, ", "))
	}

	referenceListing, err := extractCPIOListing(referenceArchivePath)
	if err != nil {
		t.Logf("Could not extract reference archive listing: %v", err)
	} else {
		t.Logf("Reference archive contains: %s", strings.Join(referenceListing, ", "))
	}

	// Verify both archives can be listed
	if len(ourListing) > 0 && len(referenceListing) > 0 {
		// Both should have similar entries (we add "." first, macOS cpio might structure differently)
		t.Logf("Archive structure comparison: our=%d entries, reference=%d entries", len(ourListing), len(referenceListing))

		// Verify we have the expected files (accounting for "." entry)
		hasFile1 := false
		hasFile2 := false
		for _, entry := range ourListing {
			if strings.Contains(entry, "file1.txt") {
				hasFile1 = true
			}
			if strings.Contains(entry, "file2.txt") {
				hasFile2 = true
			}
		}
		if !hasFile1 {
			t.Error("Our archive does not contain file1.txt")
		}
		if !hasFile2 {
			t.Error("Our archive does not contain file2.txt")
		}
	} else if len(ourListing) == 0 {
		t.Error("Failed to extract listing from our archive")
	}
}

// extractCPIOListing extracts the file listing from a CPIO archive using cpio command
func extractCPIOListing(archivePath string) ([]string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	cmd := exec.Command("cpio", "-it")
	cmd.Stdin = file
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

// TestMacOSCPIOCompatibility tests that our archives can be read by macOS cpio tool
func TestMacOSCPIOCompatibility(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping macOS cpio compatibility test on non-macOS platform")
	}

	// Check if cpio is available
	if _, err := exec.LookPath("cpio"); err != nil {
		t.Skip("cpio command not found, skipping compatibility test")
	}

	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	archivePath := filepath.Join(tmpDir, "test.cpio")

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

	// Create our CPIO archive
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("Failed to create archive file: %v", err)
	}
	err = CreateArchive(inputDir, archiveFile)
	archiveFile.Close()
	if err != nil {
		t.Fatalf("CreateArchive failed: %v", err)
	}

	// Try to list it with macOS cpio
	file, err := os.Open(archivePath)
	if err != nil {
		t.Fatalf("Failed to open archive: %v", err)
	}
	defer file.Close()

	cmd := exec.Command("cpio", "-itv")
	cmd.Stdin = file
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("macOS cpio failed to read our archive: %v\nOutput: %s", err, string(output))
	}

	// Verify output contains expected files
	outputStr := string(output)
	if !strings.Contains(outputStr, "file1.txt") {
		t.Error("Archive listing does not contain file1.txt")
	}
	if !strings.Contains(outputStr, "file2.txt") {
		t.Error("Archive listing does not contain file2.txt")
	}

	t.Logf("macOS cpio successfully read our archive:\n%s", outputStr)
}
