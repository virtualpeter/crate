package gobom

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSidecarBOMRecord(t *testing.T) {
	entries := []Entry{
		{BOMEntry: BOMEntry{Path: ".", Type: TypeDir, Mode: 0o40755}},
		{BOMEntry: BOMEntry{Path: "./hello", Type: TypeFile, Mode: 0o100644, Size: 6, Checksum: 1}},
		{BOMEntry: BOMEntry{Path: "./._hello", Type: TypeFile, Mode: 0o100644, Sidecar: true}},
		{BOMEntry: BOMEntry{Path: "./alias", Type: TypeLink, Mode: 0o120755, LinkName: "hello"}},
		{BOMEntry: BOMEntry{Path: "./._alias", Type: TypeFile, Mode: 0o120755, Sidecar: true}},
	}
	path := filepath.Join(t.TempDir(), "Bom")
	if err := WriteEntries(path, entries); err != nil {
		t.Fatal(err)
	}
	got, err := ReadBOM(path)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]BOMEntry{}
	for _, e := range got {
		byPath[e.Path] = e
	}
	sc := byPath["./._hello"]
	if !sc.Sidecar || sc.Mode != 0o100644 || sc.Size != 0 || sc.Checksum != 0 || sc.UID != 0 {
		t.Fatalf("file sidecar: %+v", sc)
	}
	link := byPath["./._alias"]
	if !link.Sidecar || link.Mode != 0o120755 {
		t.Fatalf("symlink sidecar: %+v", link)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
