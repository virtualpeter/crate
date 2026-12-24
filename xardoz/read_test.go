package xardoz_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/virtualpeter/xardoz"
)

func TestOpenPackage(t *testing.T) {
	dir, input := stage(t)
	path := filepath.Join(t.TempDir(), "test.pkg")
	if err := xardoz.Create(dir, path); err != nil {
		t.Fatal(err)
	}
	a, err := xardoz.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, name := range []string{"Payload", "Bom", "PackageInfo"} {
		got, err := a.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(got, input[name]) {
			t.Fatalf("%s: decoded %d bytes, want %d", name, len(got), len(input[name]))
		}
	}
	r, n, err := a.StoredReaderAt("Payload")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, input["Payload"]) {
		t.Fatal("stored Payload mismatch")
	}
}

func TestOpenReaderAt(t *testing.T) {
	dir, input := stage(t)
	path := filepath.Join(t.TempDir(), "test.pkg")
	if err := xardoz.Create(dir, path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := xardoz.OpenReaderAt(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	got, err := a.ReadFile("PackageInfo")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input["PackageInfo"]) {
		t.Fatalf("PackageInfo=%q", got)
	}
}

func TestOpenRejects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.xar")
	if err := os.WriteFile(path, []byte("not a xar"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := xardoz.Open(path); err == nil {
		t.Fatal("accepted a non-XAR file")
	}
}
