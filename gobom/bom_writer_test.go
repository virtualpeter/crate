package gobom

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWriterRoundTrip(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(root, "d"), 0755))
	must(os.WriteFile(filepath.Join(root, "d", "data"), []byte("Hello"), 0755))
	must(os.Symlink("d/data", filepath.Join(root, "sym")))
	must(os.WriteFile(filepath.Join(root, ".hidden"), nil, 0644))
	// Enough siblings to require at least three leaves. The grandchild's
	// parent and its key will be on different pages.
	const siblings = 1100
	for i := range siblings {
		must(os.WriteFile(filepath.Join(root, fmt.Sprintf("file %04d", i)), nil, 0644))
	}
	path := filepath.Join(t.TempDir(), "Bom")
	must(Generate(root, path))
	first, err := os.ReadFile(path)
	must(err)
	must(WriteFullBOM(root, path))
	second, err := os.ReadFile(path)
	must(err)
	if !bytes.Equal(first, second) {
		t.Error("same input produced different BOMs")
	}

	check := func(t *testing.T, path string) {
		t.Helper()
		entries, err := ReadBOM(path)
		if err != nil {
			t.Fatal(err)
		}
		seen := make(map[string]BOMEntry)
		for _, e := range entries {
			seen[e.Path] = e
		}
		if len(entries) != siblings+5 || len(seen) != len(entries) {
			t.Fatalf("got %d entries (%d unique), want %d", len(entries), len(seen), siblings+5)
		}
		for i := range siblings {
			if seen[fmt.Sprintf("./file %04d", i)].Type != TypeFile {
				t.Fatalf("missing file %04d", i)
			}
		}
		if seen["."].Type != TypeDir || seen["./d"].Type != TypeDir || seen["./.hidden"].Checksum != math.MaxUint32 {
			t.Error("missing directory or hidden file")
		}
		if e := seen["./d/data"]; e.Size != 5 || e.Checksum != 2880899316 {
			t.Errorf("unexpected file metadata: %+v", e)
		}
		if e := seen["./sym"]; e.Type != TypeLink || e.LinkName != "d/data" || e.Size != 6 || e.Checksum != 1450531218 {
			t.Errorf("unexpected symlink metadata: %+v", e)
		}
	}
	t.Run("Go", func(t *testing.T) { check(t, path) })
	t.Run("Apple", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("requires Apple's mkbom and lsbom")
		}
		control := filepath.Join(t.TempDir(), "Apple.bom")
		if out, err := exec.Command("/usr/bin/mkbom", root, control).CombinedOutput(); err != nil {
			t.Fatalf("mkbom: %v: %s", err, out)
		}
		list := func(file string) []string {
			out, err := exec.Command("/usr/bin/lsbom", file).CombinedOutput()
			if err != nil {
				t.Fatalf("lsbom: %v: %s", err, out)
			}
			lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			slices.Sort(lines)
			return lines
		}
		got, want := list(path), list(control)
		if len(got) != len(want) || len(want) != siblings+5 {
			t.Fatalf("lsbom listed %d entries for Go, %d for Apple; want %d", len(got), len(want), siblings+5)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("lsbom: got %q, Apple %q", got[i], want[i])
			}
		}
		check(t, control)
	})
}

// Inspect the index independently of ReadBOM, which only needs the first
// child of a branch and doesn't use BomInfo.
type testImage []byte

func (b testImage) block(id uint32) []byte {
	word := binary.BigEndian.Uint32
	p := b[word(b[16:])+4+8*id:]
	return b[word(p):][:word(p[4:])]
}

func (b testImage) named(t *testing.T, name string) []byte {
	t.Helper()
	word := binary.BigEndian.Uint32
	dir := b[word(b[24:]):]
	count := word(dir)
	dir = dir[4:]
	for range count {
		end := 5 + int(dir[4])
		if string(dir[5:end]) == name {
			return b.block(word(dir))
		}
		dir = dir[end:]
	}
	t.Fatalf("missing %s", name)
	return nil
}

func TestWriterPageSplit(t *testing.T) {
	// A 4096-byte page holds 510 pairs after its 12-byte header.
	items := []catalogItem{{name: ".", meta: BOMEntry{Type: TypeDir}}}
	for i := range 510 {
		items = append(items, catalogItem{parent: 1, name: fmt.Sprintf("%03d", i), meta: BOMEntry{Type: TypeFile}})
	}
	word := binary.BigEndian.Uint32
	for _, n := range []int{510, 511} {
		data, err := encodeBOM(items[:n])
		if err != nil {
			t.Fatal(err)
		}
		b := testImage(data)
		root := b.block(word(b.named(t, "Paths")[8:]))
		if n == 510 {
			if word(root) != 1<<16|510 {
				t.Fatal("expected one full leaf")
			}
			continue
		}
		// mkbom stores one separator and two child IDs, not two pairs.
		if word(root) != 1 {
			t.Fatal("expected a branch with one separator")
		}
		left, key, right := word(root[12:]), word(root[16:]), word(root[20:])
		a, z := b.block(left), b.block(right)
		ac, zc := binary.BigEndian.Uint16(a[2:]), binary.BigEndian.Uint16(z[2:])
		if ac+zc != 511 || word(a[4:]) != right || word(z[8:]) != left || word(a[12+8*ac-4:]) != key {
			t.Fatal("inconsistent leaf counts, links or separator key")
		}
	}
}

func TestWriterAggregateSize(t *testing.T) {
	// /usr/bin/mkbom -i with two 3.2 GB files reports the low word of
	// their sum in BomInfo. Test without creating or hashing 6.4 GB.
	file := BOMEntry{Type: TypeFile, Size: 3_200_000_000}
	data, err := encodeBOM([]catalogItem{
		{name: ".", meta: BOMEntry{Type: TypeDir}},
		{parent: 1, name: "a", meta: file},
		{parent: 1, name: "b", meta: file},
	})
	if err != nil {
		t.Fatal(err)
	}
	info := testImage(data).named(t, "BomInfo")
	if got := binary.BigEndian.Uint32(info[20:]); got != 0x7d784000 {
		t.Errorf("aggregate size = %#x, want 0x7d784000", got)
	}
}
