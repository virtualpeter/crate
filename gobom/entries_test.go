package gobom

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteEntries(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "b", "c"), 0755))
	must(os.WriteFile(filepath.Join(root, "b", "file"), []byte("hello\n"), 0644))
	must(os.Link(filepath.Join(root, "b", "file"), filepath.Join(root, "a-link")))
	must(os.Symlink("b/file", filepath.Join(root, "z")))
	want := filepath.Join(t.TempDir(), "want")
	must(WritePackageBOM(root, want))

	var sum Cksum
	sum.Write([]byte("hello\n"))
	if sum.Sum32() != 3015617425 { // cksum of "hello\n"
		t.Fatalf("Cksum = %d", sum.Sum32())
	}
	info := func(name string) BOMEntry {
		fi, err := os.Lstat(filepath.Join(root, name))
		must(err)
		mode := uint16(fi.Mode().Perm())
		switch {
		case fi.IsDir():
			mode |= 0o040000
		case fi.Mode()&os.ModeSymlink != 0:
			mode |= 0o120000
		default:
			mode |= 0o100000
		}
		return BOMEntry{Mode: mode, ModTime: uint32(fi.ModTime().Unix())}
	}
	entry := func(path string, typ uint8, inode uint64) Entry {
		e := Entry{BOMEntry: info(path), Inode: inode}
		e.Path, e.Type = path, typ
		if typ == TypeFile {
			e.Size, e.Checksum = 6, sum.Sum32()
		}
		if typ == TypeLink {
			e.LinkName = "b/file"
		}
		return e
	}
	// Siblings are deliberately out of order; WriteEntries sorts them.
	entries := []Entry{
		entry(".", TypeDir, 0),
		entry("./z", TypeLink, 0),
		entry("./b", TypeDir, 0),
		entry("./b/file", TypeFile, 7),
		entry("./b/c", TypeDir, 0),
		entry("./a-link", TypeFile, 7),
	}
	got := filepath.Join(t.TempDir(), "got")
	must(WriteEntries(got, entries))
	a, err := os.ReadFile(want)
	must(err)
	b, err := os.ReadFile(got)
	must(err)
	if !bytes.Equal(a, b) {
		t.Fatal("BOM from entries differs from BOM of the same directory")
	}

	for name, bad := range map[string][]Entry{
		"empty":    nil,
		"no root":  entries[1:],
		"orphan":   {entries[0], {BOMEntry: BOMEntry{Path: "./x/y", Type: TypeFile}}},
		"unrooted": {entries[0], {BOMEntry: BOMEntry{Path: "x", Type: TypeFile}}},
		"dup":      {entries[0], entries[2], entries[2]},
		"device":   {entries[0], {BOMEntry: BOMEntry{Path: "./d", Type: TypeDev}}},
	} {
		if err := WriteEntries(filepath.Join(t.TempDir(), "bad"), bad); err == nil {
			t.Errorf("%s: accepted invalid entries", name)
		}
	}
}
