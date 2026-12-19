package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppleDoubleRoundTrip(t *testing.T) {
	attrs := map[string][]byte{
		"com.apple.FinderInfo":   append(bytes.Repeat([]byte{0}, 31), 1),
		"com.apple.ResourceFork": []byte("rsrc-bytes"),
		"com.example.note":       []byte("sidecar-value"),
		"com.apple.provenance":   []byte{1, 2, 3},
	}
	got, err := decodeAppleDouble(encodeAppleDouble(attrs))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got["com.apple.FinderInfo"], attrs["com.apple.FinderInfo"]) ||
		!bytes.Equal(got["com.apple.ResourceFork"], attrs["com.apple.ResourceFork"]) ||
		!bytes.Equal(got["com.example.note"], attrs["com.example.note"]) ||
		!bytes.Equal(got["com.apple.provenance"], attrs["com.apple.provenance"]) {
		t.Fatalf("round trip: %#v", got)
	}
}

func TestAppleDoubleMatchesPkgbuildLayout(t *testing.T) {
	// Provenance-only sidecar measured from pkgbuild on this Mac: 163 bytes,
	// Finder info slot covering ATTR, empty resource fork at the end.
	data := encodeAppleDouble(map[string][]byte{
		"com.apple.provenance": {1, 2, 0, ',', '&', 0x1e, 'I', 'i', '.', 0xac, 0x9c},
	})
	if len(data) != 163 {
		t.Fatalf("provenance sidecar length %d, want 163", len(data))
	}
	if string(data[0:4]) != "\x00\x05\x16\x07" || string(data[8:24]) != "Mac OS X        " {
		t.Fatalf("header %q", data[:24])
	}
}

func TestReadHostXattr(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	name := "com.example.crate"
	if runtime.GOOS == "linux" {
		name = "user.crate"
	}
	if err := setXattrForTest(path, name, []byte("value")); err != nil {
		t.Skip(err)
	}
	n := node{name: "./file", source: path}
	attrs, err := readNodeAttrs(n)
	if err != nil {
		t.Fatal(err)
	}
	if string(attrs[name]) != "value" {
		t.Fatalf("attrs %#v", attrs)
	}
}
