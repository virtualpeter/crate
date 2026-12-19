package xardoz_test

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/virtualpeter/xardoz"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func stage(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	input := map[string][]byte{
		"Bom":         bytes.Repeat([]byte("BOMStore"), 512),
		"PackageInfo": []byte(`<pkg-info identifier="org.example.test"/>`),
		"Payload":     {0x1f, 0x8b, 8, 0, 1, 2, 3},
	}
	for name, data := range input {
		must(t, os.WriteFile(filepath.Join(dir, name), data, 0644))
	}
	// Crate also keeps the staged source tree here. Never package it directly.
	must(t, os.Mkdir(filepath.Join(dir, "pkgroot"), 0755))
	return dir, input
}

// Read the wire format independently of the writer, including the heap offset
// origin. Merely decompressing the TOC missed overwrites of the first member.
func TestPackageArchive(t *testing.T) {
	dir, input := stage(t)
	path := filepath.Join(t.TempDir(), "test.pkg")
	if err := xardoz.Create(dir, path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	if len(b) < 28 || string(b[:8]) != "xar!\x00\x1c\x00\x01" || be.Uint32(b[24:28]) != 1 {
		t.Fatal("expected XAR v1 header with SHA-1 digest")
	}
	n := be.Uint64(b[8:16])
	if len(b) < 28+sha1.Size || n > uint64(len(b)-28-sha1.Size) {
		t.Fatal("truncated XAR")
	}
	toc, heap := b[28:28+n], b[28+n:]
	digest := sha1.Sum(toc)
	if !bytes.Equal(heap[:sha1.Size], digest[:]) {
		t.Fatal("missing or incorrect compressed TOC checksum at heap offset 0")
	}
	z, err := zlib.NewReader(bytes.NewReader(toc))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	must(t, z.Close())
	if be.Uint64(b[16:24]) != uint64(len(raw)) {
		t.Fatal("wrong uncompressed TOC length")
	}
	var doc struct {
		Checksum struct {
			Style  string `xml:"style,attr"`
			Size   int    `xml:"size"`
			Offset int    `xml:"offset"`
		} `xml:"toc>checksum"`
		Files []struct {
			ID    int    `xml:"id,attr"`
			Name  string `xml:"name"`
			Type  string `xml:"type"`
			Mode  string `xml:"mode"`
			User  string `xml:"user"`
			Group string `xml:"group"`
			Data  struct {
				Length   int `xml:"length"`
				Offset   int `xml:"offset"`
				Size     int `xml:"size"`
				Encoding struct {
					Style string `xml:"style,attr"`
				} `xml:"encoding"`
				Archived  string `xml:"archived-checksum"`
				Extracted string `xml:"extracted-checksum"`
			} `xml:"data"`
		} `xml:"toc>file"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Checksum.Style != "sha1" || doc.Checksum.Size != sha1.Size || doc.Checksum.Offset != 0 {
		t.Fatalf("invalid TOC checksum declaration: %+v", doc.Checksum)
	}
	end := sha1.Size
	ids := make(map[int]bool)
	for _, f := range doc.Files {
		want, exists := input[f.Name]
		d := f.Data
		if !exists || d.Offset != end || d.Size != len(want) || d.Length <= 0 {
			t.Fatalf("invalid member: %+v", f)
		}
		info, err := os.Stat(filepath.Join(dir, f.Name))
		must(t, err)
		if f.ID <= 0 || ids[f.ID] || f.Type != "file" || f.Mode != fmt.Sprintf("%04o", info.Mode().Perm()) || f.User != "root" || f.Group != "wheel" {
			t.Fatalf("invalid member metadata: %+v", f)
		}
		ids[f.ID] = true
		end += d.Length
		if end > len(heap) {
			t.Fatalf("truncated %s", f.Name)
		}
		stored := heap[d.Offset:end]
		extracted := stored
		if f.Name == "Payload" {
			if d.Encoding.Style != "application/octet-stream" || d.Length != len(want) {
				t.Fatalf("Payload must remain uncompressed in XAR: %+v", f)
			}
		} else {
			if d.Encoding.Style != "application/x-gzip" {
				t.Fatalf("%s must use application/x-gzip: %+v", f.Name, f)
			}
			if f.Name == "Bom" && d.Length >= len(want) {
				t.Fatalf("expected Bom to compress: %d >= %d", d.Length, len(want))
			}
			zr, err := zlib.NewReader(bytes.NewReader(stored))
			must(t, err)
			extracted, err = io.ReadAll(zr)
			must(t, err)
			must(t, zr.Close())
		}
		if !bytes.Equal(extracted, want) {
			t.Fatalf("corrupt %s", f.Name)
		}
		if d.Archived != fmt.Sprintf("%x", sha1.Sum(stored)) || d.Extracted != fmt.Sprintf("%x", sha1.Sum(want)) {
			t.Fatalf("bad %s digest", f.Name)
		}
		delete(input, f.Name)
	}
	if len(input) != 0 || end != len(heap) {
		t.Fatal("missing files or trailing data")
	}
}

func TestInvalidMemberPreservesOutput(t *testing.T) {
	for _, name := range []string{"Bom", "PackageInfo", "Payload"} {
		for _, kind := range []string{"missing", "empty", "directory", "symlink"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				dir, _ := stage(t)
				src := filepath.Join(dir, name)
				must(t, os.Remove(src))
				switch kind {
				case "empty":
					must(t, os.WriteFile(src, nil, 0644))
				case "directory":
					must(t, os.Mkdir(src, 0755))
				case "symlink":
					must(t, os.WriteFile(filepath.Join(dir, "target"), []byte("data"), 0644))
					must(t, os.Symlink("target", src))
				}
				dest := t.TempDir()
				path := filepath.Join(dest, "existing.pkg")
				must(t, os.WriteFile(path, []byte("original"), 0600))
				if err := xardoz.Create(dir, path); err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("expected an error naming %s, got %v", name, err)
				}
				got, err := os.ReadFile(path)
				must(t, err)
				entries, err := os.ReadDir(dest)
				must(t, err)
				if string(got) != "original" || len(entries) != 1 {
					t.Fatalf("destination changed or temporary files left: %v", entries)
				}
			})
		}
	}
}

func TestRejectOutputAliases(t *testing.T) {
	dir, input := stage(t)
	src := filepath.Join(dir, "Payload")
	hard, sym := filepath.Join(dir, "hard"), filepath.Join(dir, "sym")
	must(t, os.Link(src, hard))
	must(t, os.Symlink(src, sym))
	for _, dest := range []string{src, hard, sym, dir, ""} {
		if err := xardoz.Create(dir, dest); err == nil {
			t.Errorf("accepted output %q", dest)
		}
	}
	for _, name := range []string{src, hard, sym} {
		data, err := os.ReadFile(name)
		must(t, err)
		if !bytes.Equal(data, input["Payload"]) {
			t.Fatalf("overwrote %s", name)
		}
	}
}

func TestReplacePackage(t *testing.T) {
	dir, _ := stage(t)
	dest := t.TempDir()
	path, old := filepath.Join(dest, "test.pkg"), filepath.Join(dest, "previous")
	must(t, os.WriteFile(path, []byte("previous package"), 0600))
	must(t, os.Link(path, old))
	must(t, xardoz.Create(dir, path))
	prev, err := os.ReadFile(old)
	must(t, err)
	current, err := os.ReadFile(path)
	must(t, err)
	info, err := os.Stat(path)
	must(t, err)
	if string(prev) != "previous package" || !bytes.HasPrefix(current, []byte("xar!")) || info.Mode().Perm()&0077 != 0 {
		t.Fatal("replacement changed the old inode, widened permissions or failed to publish the new package")
	}
}
