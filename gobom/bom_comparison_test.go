package gobom

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// findMkBOMForTest looks for the mkbom command (for testing only)
func findMkBOMForTest() (string, error) {
	// Try PATH lookup first
	if path, err := exec.LookPath("mkbom"); err == nil {
		return path, nil
	}
	// Check common locations
	locations := []string{"/usr/bin/mkbom", "/usr/sbin/mkbom"}
	for _, loc := range locations {
		if _, err := os.Stat(loc); err == nil {
			return loc, nil
		}
	}
	return "", fmt.Errorf("mkbom not found")
}

// TestMkBOMComparisonSuite runs a comprehensive comparison between mkbom and gobom
func TestMkBOMComparisonSuite(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping mkbom comparison tests on non-macOS platform")
	}

	// Check if mkbom is available
	if _, err := findMkBOMForTest(); err != nil {
		t.Skip("mkbom command not found, skipping comparison tests")
	}

	tests := []struct {
		name        string
		setupFunc   func(string) error
		description string
	}{
		{
			name:        "SimpleFiles",
			setupFunc:   setupSimpleFiles,
			description: "Simple file structure with files in root",
		},
		{
			name:        "NestedDirectories",
			setupFunc:   setupNestedDirectories,
			description: "Nested directory structure",
		},
		{
			name:        "MixedContent",
			setupFunc:   setupMixedContent,
			description: "Mix of files, directories, and nested structures",
		},
		{
			name:        "EmptyDirectory",
			setupFunc:   setupEmptyDirectory,
			description: "Single empty directory",
		},
		{
			name:        "DeepNesting",
			setupFunc:   setupDeepNesting,
			description: "Deeply nested directory structure",
		},
		{
			name:        "ManyFiles",
			setupFunc:   setupManyFiles,
			description: "Many files in a single directory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			inputDir := filepath.Join(tmpDir, "input")
			gobomPath := filepath.Join(tmpDir, "gobom.bom")
			mkbomPath := filepath.Join(tmpDir, "mkbom.bom")

			// Setup test directory
			if err := os.MkdirAll(inputDir, 0755); err != nil {
				t.Fatalf("Failed to create input directory: %v", err)
			}

			if err := tt.setupFunc(inputDir); err != nil {
				t.Fatalf("Failed to setup test directory: %v", err)
			}

			// Generate BOMs
			if err := Generate(inputDir, gobomPath); err != nil {
				t.Fatalf("gobom.Generate failed: %v", err)
			}

			mkbomCmd, err := findMkBOMForTest()
			if err != nil {
				t.Fatalf("mkbom not found: %v", err)
			}
			cmd := exec.Command(mkbomCmd, inputDir, mkbomPath)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("mkbom failed: %v\nOutput: %s", err, string(output))
			}

			// Compare BOMs
			compareBOMs(t, gobomPath, mkbomPath, tt.description)
		})
	}
}

// compareBOMs performs comprehensive comparison between two BOM files
func compareBOMs(t *testing.T, gobomPath, mkbomPath, description string) {
	// 1. Verify both files exist and have content
	gobomInfo, err := os.Stat(gobomPath)
	if err != nil {
		t.Fatalf("Failed to stat gobom file: %v", err)
	}
	mkbomInfo, err := os.Stat(mkbomPath)
	if err != nil {
		t.Fatalf("Failed to stat mkbom file: %v", err)
	}

	t.Logf("BOM file sizes - gobom: %d bytes, mkbom: %d bytes", gobomInfo.Size(), mkbomInfo.Size())

	// 2. Verify both start with BOMStore magic
	gobomData, err := os.ReadFile(gobomPath)
	if err != nil {
		t.Fatalf("Failed to read gobom file: %v", err)
	}
	mkbomData, err := os.ReadFile(mkbomPath)
	if err != nil {
		t.Fatalf("Failed to read mkbom file: %v", err)
	}

	if len(gobomData) < 8 || string(gobomData[:8]) != "BOMStore" {
		t.Error("gobom file does not start with BOMStore magic")
	}
	if len(mkbomData) < 8 || string(mkbomData[:8]) != "BOMStore" {
		t.Error("mkbom file does not start with BOMStore magic")
	}

	// Use the same independent reader for both files. ReadBOM alone can
	// reconstruct paths even when the native B-tree lookup omits entries.
	actual, err := extractBOMEntries(gobomPath)
	if err != nil {
		t.Fatalf("lsbom rejected gobom output: %v", err)
	}
	gobomEntries, gobomErr := ReadBOM(gobomPath)
	mkbomEntriesString, mkbomErr := extractBOMEntries(mkbomPath)

	if gobomErr != nil {
		t.Fatalf("ReadBOM could not read gobom file: %v", gobomErr)
	} else {
		t.Logf("gobom BOM contains %d entries (read with ReadBOM)", len(gobomEntries))
	}

	if mkbomErr != nil {
		t.Fatalf("lsbom could not read mkbom file (this should not happen): %v", mkbomErr)
	}
	t.Logf("mkbom BOM contains %d entries (read with system lsbom)", len(mkbomEntriesString))
	compareBOMEntries(t, actual, mkbomEntriesString)

	// 4. Compare entries if both are readable
	if gobomErr == nil && mkbomErr == nil {
		// Convert gobom entries to string format for comparison
		gobomEntriesString := make([]BOMEntryString, len(gobomEntries))
		for i, e := range gobomEntries {
			gobomEntriesString[i] = BOMEntryString{
				Path:     e.Path,
				Mode:     fmt.Sprintf("%o", e.Mode),
				UID:      fmt.Sprintf("%d", e.UID),
				GID:      fmt.Sprintf("%d", e.GID),
				Size:     fmt.Sprintf("%d", e.Size),
				Checksum: fmt.Sprintf("%d", e.Checksum),
				LinkName: e.LinkName,
				IsDir:    e.Type == TypeDir,
				IsFile:   e.Type == TypeFile,
				IsLink:   e.Type == TypeLink,
			}
		}
		compareBOMEntries(t, gobomEntriesString, mkbomEntriesString)
	}

	// 5. Compare file structure (header, etc.)
	compareBOMStructure(t, gobomData, mkbomData)
}

// extractBOMEntries extracts entries from a BOM file using lsbom
func extractBOMEntries(bomPath string) ([]BOMEntryString, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "lsbom", bomPath)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	entries := make([]BOMEntryString, 0, len(lines))

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		entry, err := parseBOMEntryString(line)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

// BOMEntryString represents a single entry from lsbom output (string format)
type BOMEntryString struct {
	Path     string
	Mode     string
	UID      string
	GID      string
	Size     string
	Checksum string
	LinkName string
	IsDir    bool
	IsFile   bool
	IsLink   bool
}

// parseBOMEntryString parses a line from lsbom output
// Format: path\tmode\tuid/gid\tsize\tchecksum\t[linkname]
func parseBOMEntryString(line string) (BOMEntryString, error) {
	parts := strings.Split(line, "\t")
	entry := BOMEntryString{}

	if len(parts) < 3 {
		return entry, fmt.Errorf("malformed lsbom entry: %q", line)
	}

	entry.Path = parts[0]
	entry.Mode = parts[1]

	// Parse uid/gid
	if len(parts) > 2 {
		uidGid := strings.Split(parts[2], "/")
		if len(uidGid) == 2 {
			entry.UID = uidGid[0]
			entry.GID = uidGid[1]
		}
	}

	// Determine type from mode
	if strings.HasPrefix(entry.Mode, "40") {
		entry.IsDir = true
	} else if strings.HasPrefix(entry.Mode, "10") {
		entry.IsFile = true
		if len(parts) > 4 {
			entry.Size = parts[3]
			entry.Checksum = parts[4]
		}
	} else if strings.HasPrefix(entry.Mode, "12") {
		entry.IsLink = true
		if len(parts) > 4 {
			entry.Size = parts[3]
			entry.Checksum = parts[4]
			if len(parts) > 5 {
				entry.LinkName = parts[5]
			}
		}
	}

	return entry, nil
}

// compareBOMEntries compares the entries from two BOM files
func compareBOMEntries(t *testing.T, gobomEntries, mkbomEntries []BOMEntryString) {
	if len(gobomEntries) != len(mkbomEntries) {
		t.Errorf("entry count: gobom=%d, mkbom=%d", len(gobomEntries), len(mkbomEntries))
	}
	// Sort entries by path for comparison
	sort.Slice(gobomEntries, func(i, j int) bool {
		return gobomEntries[i].Path < gobomEntries[j].Path
	})
	sort.Slice(mkbomEntries, func(i, j int) bool {
		return mkbomEntries[i].Path < mkbomEntries[j].Path
	})

	// Create path maps for easier lookup
	gobomMap := make(map[string]BOMEntryString)
	for _, e := range gobomEntries {
		gobomMap[e.Path] = e
	}

	mkbomMap := make(map[string]BOMEntryString)
	for _, e := range mkbomEntries {
		mkbomMap[e.Path] = e
	}

	// Check that all mkbom entries exist in gobom
	missingInGobom := []string{}
	for path, mkbomEntry := range mkbomMap {
		gobomEntry, exists := gobomMap[path]
		if !exists {
			missingInGobom = append(missingInGobom, path)
			continue
		}

		// Compare entry properties
		if gobomEntry.Mode != mkbomEntry.Mode {
			t.Errorf("Mode mismatch for %s: gobom=%s, mkbom=%s", path, gobomEntry.Mode, mkbomEntry.Mode)
		}
		if gobomEntry.UID != mkbomEntry.UID || gobomEntry.GID != mkbomEntry.GID {
			t.Errorf("UID/GID mismatch for %s: gobom=%s/%s, mkbom=%s/%s",
				path, gobomEntry.UID, gobomEntry.GID, mkbomEntry.UID, mkbomEntry.GID)
		}
		if gobomEntry.IsFile && mkbomEntry.IsFile {
			if gobomEntry.Size != mkbomEntry.Size {
				t.Errorf("Size mismatch for %s: gobom=%s, mkbom=%s", path, gobomEntry.Size, mkbomEntry.Size)
			}
			if gobomEntry.Checksum != mkbomEntry.Checksum {
				t.Errorf("Checksum mismatch for %s: gobom=%s, mkbom=%s", path, gobomEntry.Checksum, mkbomEntry.Checksum)
			}
		}
	}

	// Check for extra entries in gobom
	extraInGobom := []string{}
	for path := range gobomMap {
		if _, exists := mkbomMap[path]; !exists {
			extraInGobom = append(extraInGobom, path)
		}
	}

	if len(missingInGobom) > 0 {
		t.Errorf("Missing entries in gobom (found in mkbom but not in gobom): %v", missingInGobom)
	}
	if len(extraInGobom) > 0 {
		t.Errorf("Extra entries in gobom (found in gobom but not in mkbom): %v", extraInGobom)
	}

	// Summary
	t.Logf("Entry comparison: gobom=%d entries, mkbom=%d entries, missing=%d, extra=%d",
		len(gobomEntries), len(mkbomEntries), len(missingInGobom), len(extraInGobom))
}

// compareBOMStructure compares the binary structure of two BOM files
func compareBOMStructure(t *testing.T, gobomData, mkbomData []byte) {
	// Compare header
	if len(gobomData) < 32 || len(mkbomData) < 32 {
		t.Error("BOM files too small to have valid headers")
		return
	}

	// Both should start with BOMStore
	if !bytes.Equal(gobomData[0:8], []byte("BOMStore")) {
		t.Error("gobom header magic incorrect")
	}
	if !bytes.Equal(mkbomData[0:8], []byte("BOMStore")) {
		t.Error("mkbom header magic incorrect")
	}

	// Compare header fields (version, etc.)
	gobomVersion := gobomData[8:12]
	mkbomVersion := mkbomData[8:12]
	if !bytes.Equal(gobomVersion, mkbomVersion) {
		t.Logf("Version field differs: gobom=%x, mkbom=%x", gobomVersion, mkbomVersion)
	}

	// Log structure differences (not errors, just informational)
	t.Logf("Structure comparison: gobom size=%d, mkbom size=%d", len(gobomData), len(mkbomData))
}

// Setup functions for different test scenarios

func setupSimpleFiles(inputDir string) error {
	files := map[string]string{
		"file1.txt": "Hello, World!",
		"file2.txt": "Test content",
		"file3.txt": "Another file",
	}

	for name, content := range files {
		path := filepath.Join(inputDir, name)
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}

func setupNestedDirectories(inputDir string) error {
	dirs := []string{
		"dir1",
		"dir1/subdir1",
		"dir1/subdir2",
		"dir2",
		"dir2/nested",
		"dir2/nested/deep",
	}

	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(inputDir, dir), 0755); err != nil {
			return err
		}
	}

	// Add some files
	files := map[string]string{
		"dir1/file1.txt":         "Content 1",
		"dir1/subdir1/file2.txt": "Content 2",
		"dir2/nested/file3.txt":  "Content 3",
	}

	for path, content := range files {
		fullPath := filepath.Join(inputDir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			return err
		}
	}

	return nil
}

func setupMixedContent(inputDir string) error {
	// Create directories
	dirs := []string{
		"bin",
		"lib",
		"etc",
		"usr/local",
	}

	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(inputDir, dir), 0755); err != nil {
			return err
		}
	}

	// Create files
	files := map[string]string{
		"bin/executable":      "#!/bin/sh\necho hello",
		"lib/library.so":      "fake binary content",
		"etc/config.conf":     "key=value\nsetting=on",
		"usr/local/script.sh": "#!/bin/bash\necho test",
		"README.md":           "# Project\n\nDescription",
	}

	for path, content := range files {
		fullPath := filepath.Join(inputDir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if strings.HasSuffix(path, ".sh") || strings.Contains(path, "executable") {
			mode = 0755
		}
		if err := os.WriteFile(fullPath, []byte(content), mode); err != nil {
			return err
		}
	}

	return nil
}

func setupEmptyDirectory(inputDir string) error {
	// Just create an empty subdirectory
	emptyDir := filepath.Join(inputDir, "empty")
	return os.MkdirAll(emptyDir, 0755)
}

func setupDeepNesting(inputDir string) error {
	// Create a deeply nested structure
	deepPath := "level1/level2/level3/level4/level5/level6/level7/level8"
	if err := os.MkdirAll(filepath.Join(inputDir, deepPath), 0755); err != nil {
		return err
	}

	// Add a file at the deepest level
	filePath := filepath.Join(inputDir, deepPath, "deepfile.txt")
	return os.WriteFile(filePath, []byte("Deep content"), 0644)
}

func setupManyFiles(inputDir string) error {
	// Create a directory with many files
	dir := filepath.Join(inputDir, "manyfiles")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	// Create 100 files
	for i := 0; i < 100; i++ {
		filename := filepath.Join(dir, fmt.Sprintf("file%03d.txt", i))
		content := fmt.Sprintf("Content for file %d", i)
		if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
			return err
		}
	}

	return nil
}

// TestLsbomCompatibility tests that gobom-generated BOMs can be read by lsbom
func TestLsbomCompatibility(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping lsbom compatibility test on non-macOS platform")
	}

	if _, err := exec.LookPath("lsbom"); err != nil {
		t.Skip("lsbom command not found")
	}

	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	bomPath := filepath.Join(tmpDir, "test.bom")

	// Create test structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	files := map[string]string{
		"file1.txt":        "Hello, World!",
		"subdir/file2.txt": "Test content",
		"subdir/file3.txt": "More content",
	}

	for relPath, content := range files {
		fullPath := filepath.Join(inputDir, relPath)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("Failed to create subdirectory: %v", err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
	}

	// Generate BOM
	if err := Generate(inputDir, bomPath); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Try to read with lsbom
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "lsbom", bomPath)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("lsbom failed to read gobom-generated BOM: %v\nOutput: %s", err, string(output))
	}

	// Verify output contains expected entries
	outputStr := string(output)
	expectedFiles := []string{"file1.txt", "file2.txt", "file3.txt"}
	for _, expected := range expectedFiles {
		if !strings.Contains(outputStr, expected) {
			t.Errorf("lsbom output missing expected file: %s", expected)
		}
	}

	t.Logf("lsbom successfully read gobom-generated BOM:\n%s", outputStr)
}

// TestBOMFormatValidation validates the BOM format structure
func TestBOMFormatValidation(t *testing.T) {
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	bomPath := filepath.Join(tmpDir, "test.bom")

	// Create minimal test structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	if err := os.WriteFile(filepath.Join(inputDir, "test.txt"), []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Generate BOM
	if err := Generate(inputDir, bomPath); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Read and validate BOM file
	data, err := os.ReadFile(bomPath)
	if err != nil {
		t.Fatalf("Failed to read BOM file: %v", err)
	}

	// Validate header
	if len(data) < 32 {
		t.Fatal("BOM file too small")
	}

	if string(data[0:8]) != "BOMStore" {
		t.Error("BOM file does not start with BOMStore magic")
	}

	// Check minimum size (should be at least header + some content)
	if len(data) < 512 {
		t.Logf("Warning: BOM file seems very small (%d bytes)", len(data))
	}

	t.Logf("BOM file validation passed: size=%d bytes", len(data))
}
