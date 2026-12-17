package gobom

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestCLITools tests the mkbom and lsbom CLI tools
func TestCLITools(t *testing.T) {
	tmpDir := t.TempDir()
	// Never reuse a stale binary or a binary built for another OS.
	mkbomPath := filepath.Join(tmpDir, "mkbom")
	lsbomPath := filepath.Join(tmpDir, "lsbom")
	cmd := exec.Command("go", "build", "-o", tmpDir, "./cmd/mkbom", "./cmd/lsbom")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building CLI tools: %v\n%s", err, output)
	}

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

	// Test mkbom
	cmd = exec.Command(mkbomPath, inputDir, bomPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mkbom failed: %v\nOutput: %s", err, string(output))
	}

	// Verify BOM file exists
	if _, err := os.Stat(bomPath); os.IsNotExist(err) {
		t.Fatal("BOM file was not created")
	}

	// Test lsbom - paths only
	cmd = exec.Command(lsbomPath, "-s", bomPath)
	output, err = cmd.Output()
	if err != nil {
		t.Fatalf("lsbom -s failed: %v\nOutput: %s", err, string(output))
	}

	outputStr := string(output)
	if !containsLine(outputStr, "file1.txt") {
		t.Errorf("lsbom output missing file1.txt")
	}
	if !containsLine(outputStr, "subdir/file2.txt") {
		t.Errorf("lsbom output missing subdir/file2.txt")
	}

	// Test lsbom - full output
	cmd = exec.Command(lsbomPath, bomPath)
	output, err = cmd.Output()
	if err != nil {
		t.Fatalf("lsbom failed: %v\nOutput: %s", err, string(output))
	}

	outputStr = string(output)
	if !containsLine(outputStr, "file1.txt") {
		t.Errorf("lsbom full output missing file1.txt")
	}
	if !containsLine(outputStr, "subdir/file2.txt") {
		t.Errorf("lsbom full output missing subdir/file2.txt")
	}

	t.Logf("CLI tools test passed")
	t.Logf("lsbom output:\n%s", outputStr)
}

func containsLine(text, line string) bool {
	lines := splitLines(text)
	for _, l := range lines {
		if l == line || containsSubstring(l, line) {
			return true
		}
	}
	return false
}

func splitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func containsSubstring(text, substr string) bool {
	return len(text) >= len(substr) && (text == substr ||
		(len(text) > len(substr) && (text[:len(substr)] == substr ||
			text[len(text)-len(substr):] == substr ||
			containsInMiddle(text, substr))))
}

func containsInMiddle(text, substr string) bool {
	for i := 0; i <= len(text)-len(substr); i++ {
		if text[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
