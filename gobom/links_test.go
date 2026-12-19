package gobom

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestWriterHardLinks(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir, root := t.TempDir(), t.TempDir()
	src := func(name string) string { return filepath.Join(root, name) }
	must(os.Mkdir(src("d"), 0755))
	for _, name := range []string{"a", "b", "other"} {
		must(os.WriteFile(src(name), []byte("abc"), 0644))
	}
	must(os.Link(src("other"), filepath.Join(dir, "outside")))
	must(os.Link(src("b"), src("x")))
	// A 64-byte group page can only hold six names.
	group := []string{"./a"}
	for i := range 9 {
		name := fmt.Sprintf("./d/f%d", i)
		must(os.Link(src("a"), src(name)))
		group = append(group, name)
	}
	path := filepath.Join(dir, "Bom")
	must(WritePackageBOM(root, path))
	check := func(file string) {
		t.Helper()
		b, err := openBOM(file)
		must(err)
		img := testImage(b.data)
		word := binary.BigEndian.Uint32
		if got := word(img.named(t, "BomInfo")[20:]); got != 9 {
			t.Errorf("aggregate = %d, expected each inode once", got)
		}
		// Resolve the metadata block IDs independently of the link index.
		ids := make(map[string]uint32)
		must(b.walkPaths(func(v, k, meta []byte) error {
			ids[string(k[4:len(k)-1])] = word(v[4:])
			if word(meta[6:]) != 0 || word(meta[10:]) != 0 {
				t.Error("expected normalized ownership")
			}
			return nil
		}))
		if ids["a"] == ids["b"] || ids["other"] == ids["a"] || ids["other"] == ids["b"] {
			t.Fatal("distinct objects with the same contents share metadata")
		}
		want := map[uint32][]string{ids["a"]: group, ids["b"]: {"./b", "./x"}}
		hl := img.named(t, "HLIndex")
		if word(hl[16:]) != 2 {
			t.Fatalf("expected two groups, got %d", word(hl[16:]))
		}
		leaf := img.block(word(hl[8:]))
		for i := range 2 {
			descriptor := word(img.block(word(leaf[12+8*i:])))
			meta := word(img.block(word(leaf[16+8*i:])))
			var names []string
			must(b.walkTree("links", descriptor, func(value, key []byte) error {
				if len(value) != 0 || len(key) == 0 || key[len(key)-1] != 0 {
					t.Fatalf("invalid link record %x %x", value, key)
				}
				name := string(key[:len(key)-1])
				if ids[filepath.Base(name)] != meta {
					t.Errorf("%s: link key is not its shared metadata ID", name)
				}
				names = append(names, name)
				return nil
			}))
			if !slices.Equal(names, want[meta]) {
				t.Errorf("names for %d: %q, want %q", meta, names, want[meta])
			}
			delete(want, meta)
		}
		if len(want) != 0 {
			t.Fatalf("missing groups: %v", want)
		}
	}
	check(path)
	if runtime.GOOS == "darwin" {
		control := filepath.Join(dir, "Apple.bom")
		if out, err := exec.Command("/usr/bin/mkbom", root, control).CombinedOutput(); err != nil {
			t.Fatalf("mkbom: %v: %s", err, out)
		}
		original, err := openBOM(control)
		must(err)
		must(NormalizePackageOwners(control))
		normalized, err := os.ReadFile(control)
		must(err)
		must(original.walkPaths(func(_, _, meta []byte) error {
			clear(meta[6:14])
			return nil
		}))
		if !bytes.Equal(normalized, original.data) {
			t.Fatal("normalization changed more than the owner fields")
		}
		check(control)
		if appleListing(t, path) != appleListing(t, control) {
			t.Error("lsbom listings disagree")
		}
	}
}
