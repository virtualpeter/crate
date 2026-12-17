package c1p0

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPackageArchive(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "odd"), []byte("abc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "zero"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	count, size, err := CreatePackageArchive(root, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 || size != 512 || int64(buf.Len()) != size {
		t.Fatalf("count=%d, padded size=%d, actual=%d", count, size, buf.Len())
	}
	for _, entry := range []struct{ name, data string }{
		{".", ""}, {"./odd", "abc"}, {"./zero", ""}, {"TRAILER!!!", ""},
	} {
		header := buf.Next(76)
		if len(header) != 76 || string(header[:6]) != "070707" || string(header[24:36]) != "000000000000" {
			t.Fatalf("invalid odc header or ownership for %s: %q", entry.name, header)
		}
		if string(header[59:]) != fmt.Sprintf("%06o%011o", len(entry.name)+1, len(entry.data)) {
			t.Fatalf("wrong name or data length for %s: %q", entry.name, header[59:])
		}
		want := entry.name + "\x00" + entry.data
		if got := string(buf.Next(len(want))); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if len(bytes.Trim(buf.Bytes(), "\x00")) != 0 {
		t.Fatal("nonzero padding after trailer")
	}
}
