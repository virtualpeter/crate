package gobom

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// mkbom -i accepts lsbom listings, so even a multi-page Size64 tree
// can be tested against Apple without creating terabytes of files.
func appleSizeBOM(t *testing.T, sizes []uint64) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires Apple's mkbom")
	}
	var listing strings.Builder
	listing.WriteString(".\t40755\t0/0\n")
	for i, size := range sizes {
		fmt.Fprintf(&listing, "./f%04d\t100644\t0/0\t%d\t%d\n", i, size, 100+i)
	}
	path := filepath.Join(t.TempDir(), "Apple.bom")
	cmd := exec.Command("/usr/bin/mkbom", "-i", "/dev/stdin", path)
	cmd.Stdin = strings.NewReader(listing.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mkbom -i: %v: %s", err, out)
	}
	return path
}

func appleListing(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/lsbom", path).CombinedOutput()
	if err != nil {
		t.Fatalf("lsbom: %v: %s", err, out)
	}
	return string(out)
}

func TestWriterSize64(t *testing.T) {
	many := make([]uint64, 520)
	for i := range many {
		many[i] = 1<<32 + uint64(i)
	}
	for _, tc := range []struct {
		name  string
		sizes []uint64
	}{
		{"small", []uint64{0, 1 << 31, math.MaxUint32}},
		{"mixed", []uint64{math.MaxUint32, 1 << 32, 42, 1<<32 + 1, 1<<33 - 1, 1<<33 + 123, 1<<44 + 42}},
		{"multiplePages", many},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []catalogItem{{name: ".", meta: BOMEntry{Type: TypeDir, Mode: 0o40755}}}
			var large uint32
			for i, size := range tc.sizes {
				items = append(items, catalogItem{
					parent: 1,
					name:   fmt.Sprintf("f%04d", i),
					meta:   BOMEntry{Type: TypeFile, Mode: 0o100644, Size: size, Checksum: uint32(100 + i)},
				})
				if size >= 1<<32 {
					large++
				}
			}
			data, err := encodeBOM(items)
			if err != nil {
				t.Fatal(err)
			}
			tree := testImage(data).named(t, "Size64")
			if got := binary.BigEndian.Uint32(tree[16:]); got != large {
				t.Fatalf("Size64 has %d rows, want %d", got, large)
			}
			path := filepath.Join(t.TempDir(), "Bom")
			if err := os.WriteFile(path, data, 0644); err != nil {
				t.Fatal(err)
			}
			check := func(t *testing.T, path string) {
				t.Helper()
				entries, err := ReadBOM(path)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != len(items) {
					t.Fatalf("got %d entries, want %d", len(entries), len(items))
				}
				for i, e := range entries[1:] {
					want := items[i+1]
					if e.Path != "./"+want.name || e.Size != want.meta.Size || e.Checksum != want.meta.Checksum {
						t.Fatalf("got %+v, want %s size %d checksum %d", e, want.name, want.meta.Size, want.meta.Checksum)
					}
				}
			}
			check(t, path)
			t.Run("Apple", func(t *testing.T) {
				control := appleSizeBOM(t, tc.sizes)
				check(t, control)
				if appleListing(t, path) != appleListing(t, control) {
					t.Fatal("Apple lsbom returned different listings for the Go and Apple BOMs")
				}
			})
		})
	}
}

// cksum and mkbom both report 3887939876 for 4 GiB + 123 zero bytes.
// Zero bytes leave the running CRC at zero until the length is folded in.
const sparseSize = 1<<32 + 123
const sparseChecksum = 3887939876

func TestWriterSize64Checksum(t *testing.T) {
	if got := catalogCRC(0).sum(sparseSize); got != sparseChecksum {
		t.Fatalf("cksum = %d, want %d", got, sparseChecksum)
	}
}

func TestWriterSize64Sparse(t *testing.T) {
	if os.Getenv("GOBOM_TEST_LARGE") != "1" {
		t.Skip("set GOBOM_TEST_LARGE=1 to checksum a file just over 4 GiB")
	}
	root := t.TempDir()
	file := filepath.Join(root, "large")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, sparseSize); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Bom")
	if err := Generate(root, path); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadBOM(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[1].Size != sparseSize || entries[1].Checksum != sparseChecksum {
		t.Fatalf("unexpected sparse file entries: %+v", entries)
	}
	if runtime.GOOS == "darwin" {
		control := filepath.Join(t.TempDir(), "Apple.bom")
		if out, err := exec.Command("/usr/bin/mkbom", root, control).CombinedOutput(); err != nil {
			t.Fatalf("mkbom: %v: %s", err, out)
		}
		if got, want := appleListing(t, path), appleListing(t, control); got != want {
			t.Fatalf("lsbom: got %q, Apple %q", got, want)
		}
	}
}
