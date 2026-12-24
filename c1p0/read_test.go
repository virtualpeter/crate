package c1p0

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReaderRoundTrip(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(root, "dir", "link")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, _, err := CreatePackageArchive(root, &buf); err != nil {
		t.Fatal(err)
	}
	r := NewReader(bytes.NewReader(buf.Bytes()))
	got := map[string]string{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		got[h.Name] = string(body)
	}
	if got["./dir/file"] != "hello" || got["./dir/link"] != "file" {
		t.Fatalf("got %#v", got)
	}
}
