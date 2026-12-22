package gobom

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPackageBOM(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a/b/file": "Content 1", "a/empty": ""} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "Bom")
	if err := WritePackageBOM(root, path); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadBOM(path)
	if err != nil {
		t.Fatal(err)
	}
	// Values from macOS mkbom/lsbom, also checked on Linux.
	want := map[string]uint32{
		".": 0, "./a": 0, "./a/b": 0,
		"./a/b/file": 3611916112, "./a/empty": 4294967295,
	}
	for _, e := range entries {
		if sum, ok := want[e.Path]; !ok || sum != e.Checksum || e.UID != 0 || e.GID != 0 {
			t.Errorf("unexpected BOM entry: %+v", e)
		}
		delete(want, e.Path)
	}
	if len(want) != 0 {
		t.Errorf("missing entries: %v", want)
	}

	if err := ClearRootMode(path); err != nil {
		t.Fatal(err)
	}
	cleared, err := ReadBOM(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range cleared {
		if e.Path == "." {
			if e.Mode != 0 || e.Type != TypeDir {
				t.Errorf("root after ClearRootMode: %+v", e)
			}
		} else if e != entries[i] {
			t.Errorf("ClearRootMode changed %+v to %+v", entries[i], e)
		}
	}
}

func TestSetOwners(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Bom")
	if err := WritePackageBOM(root, path); err != nil {
		t.Fatal(err)
	}
	if err := SetOwners(path, map[string]Owner{"./file": {UID: 0, GID: 80}}); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadBOM(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Path {
		case "./file":
			if e.UID != 0 || e.GID != 80 {
				t.Errorf("./file owner %d/%d, want 0/80", e.UID, e.GID)
			}
		default:
			if e.UID != 0 || e.GID != 0 {
				t.Errorf("%s owner %d/%d, want 0/0", e.Path, e.UID, e.GID)
			}
		}
	}
	if err := SetOwners(path, map[string]Owner{"./missing": {}}); err == nil {
		t.Fatal("missing path accepted")
	}
}

func TestReadBOM(t *testing.T) {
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

	// Generate BOM
	if err := Generate(inputDir, bomPath); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Read BOM
	entries, err := ReadBOM(bomPath)
	if err != nil {
		t.Fatalf("ReadBOM failed: %v", err)
	}

	if len(entries) == 0 {
		t.Fatal("ReadBOM returned 0 entries")
	}

	// Verify we have expected entries
	entryMap := make(map[string]BOMEntry)
	for _, e := range entries {
		entryMap[e.Path] = e
	}

	// Paths should have "./" prefix to match mkbom format
	expectedPaths := []string{".", "./file1.txt", "./subdir", "./subdir/file2.txt"}
	for _, path := range expectedPaths {
		if _, exists := entryMap[path]; !exists {
			t.Errorf("Missing expected entry: %s", path)
		}
	}

	t.Logf("Successfully read %d entries from BOM", len(entries))
	for _, e := range entries {
		t.Logf("  %s (type=%d, mode=%o, uid=%d, gid=%d)", e.Path, e.Type, e.Mode, e.UID, e.GID)
	}
}
