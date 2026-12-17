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
	"testing"

	"github.com/virtualpeter/xardoz"
)

// Read the wire format independently of the writer, including the heap offset
// origin. Merely decompressing the TOC missed overwrites of the first member.
func TestPackageArchive(t *testing.T) {
	dir := t.TempDir()
	input := map[string][]byte{
		"Bom":         bytes.Repeat([]byte("BOMStore"), 512),
		"PackageInfo": []byte(`<pkg-info identifier="org.example.test"/>`),
		"Payload":     {0x1f, 0x8b, 8, 0, 1, 2, 3},
	}
	for name, data := range input {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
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
	z.Close()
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
			Name string `xml:"name"`
			Data struct {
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
	for _, f := range doc.Files {
		want, exists := input[f.Name]
		d := f.Data
		if !exists || d.Offset != end || d.Size != len(want) || d.Length != len(want) || d.Encoding.Style != "application/octet-stream" {
			t.Fatalf("invalid member: %+v", f)
		}
		end += d.Length
		if end > len(heap) || !bytes.Equal(heap[d.Offset:end], want) {
			t.Fatalf("corrupt %s", f.Name)
		}
		hash := fmt.Sprintf("%x", sha1.Sum(want))
		if d.Archived != hash || d.Extracted != hash {
			t.Fatalf("bad %s digest", f.Name)
		}
		delete(input, f.Name)
	}
	if len(input) != 0 || end != len(heap) {
		t.Fatal("missing files or trailing data")
	}
}
