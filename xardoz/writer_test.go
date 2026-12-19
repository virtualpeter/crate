package xardoz

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/xml"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Test both sides of the 32-bit boundary without allocating a large heap.
func TestLargeTOCOffsets(t *testing.T) {
	for _, length := range []int64{1<<32 - 1, 1 << 32, 1<<32 + 123, math.MaxInt64 / 4} {
		var prefix bytes.Buffer
		err := writeTOC(&prefix, []member{
			{name: "Payload", size: length, length: length, encoding: encodingOctet, archived: strings.Repeat("f", 40), extracted: strings.Repeat("f", 40)},
			{name: "Bom", size: math.MaxInt64, length: length, encoding: encodingGzip, archived: strings.Repeat("f", 40), extracted: strings.Repeat("f", 40)},
			{name: "PackageInfo", size: math.MaxInt64, length: 24, encoding: encodingGzip, archived: strings.Repeat("f", 40), extracted: strings.Repeat("f", 40)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if prefix.Len() != heapStart+sha1.Size {
			t.Fatalf("TOC is %d bytes, want the reserved %d", prefix.Len(), heapStart+sha1.Size)
		}
		prefix.Next(headerSize)
		z, err := zlib.NewReader(&prefix)
		if err != nil {
			t.Fatal(err)
		}
		var toc struct {
			Files []struct {
				Size   int64 `xml:"data>size"`
				Length int64 `xml:"data>length"`
				Offset int64 `xml:"data>offset"`
			} `xml:"toc>file"`
		}
		if err := xml.NewDecoder(z).Decode(&toc); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if len(toc.Files) != 3 || toc.Files[0].Offset != sha1.Size || toc.Files[0].Length != length ||
			toc.Files[1].Size != math.MaxInt64 || toc.Files[1].Offset != sha1.Size+length ||
			toc.Files[2].Offset != sha1.Size+2*length {
			t.Fatalf("truncated length or offset for %d: %+v", length, toc.Files)
		}
	}
	err := writeTOC(io.Discard, []member{{name: "Payload", length: math.MaxInt64}, {name: "Bom", length: 1}})
	if err == nil {
		t.Fatal("accepted a heap past the int64 range")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestFailedPublication(t *testing.T) {
	ok := func() io.Reader { return strings.NewReader("data") }
	for name, tc := range map[string]struct {
		payload          string
		bom, packageInfo io.Reader
		want             string
	}{
		"bom read error":    {"gz", failingReader{}, ok(), "closed pipe"},
		"info read error":   {"gz", ok(), failingReader{}, "closed pipe"},
		"empty payload":     {"", ok(), ok(), "Payload is empty"},
		"empty bom":         {"gz", strings.NewReader(""), ok(), "Bom is empty"},
		"empty packageinfo": {"gz", ok(), strings.NewReader(""), "PackageInfo is empty"},
		"abort":             {"gz", nil, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			output := filepath.Join(dest, "result.pkg")
			if err := os.WriteFile(output, []byte("previous"), 0600); err != nil {
				t.Fatal(err)
			}
			w, err := NewWriter(output)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, tc.payload); err != nil {
				t.Fatal(err)
			}
			if tc.bom == nil {
				err = w.Abort()
			} else {
				err = w.Finish(tc.bom, tc.packageInfo)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %q, got %v", tc.want, err)
				}
			}
			if _, err := w.Write([]byte("x")); err == nil {
				t.Error("wrote after the package was closed")
			}
			if err := w.Finish(ok(), ok()); err == nil {
				t.Error("finished twice")
			}
			b, err := os.ReadFile(output)
			if err != nil || string(b) != "previous" {
				t.Fatalf("previous output lost: %q, %v", b, err)
			}
			if entries, err := os.ReadDir(dest); err != nil || len(entries) != 1 {
				t.Fatalf("unexpected files: %v, %v", entries, err)
			}
		})
	}
}

func TestExactReader(t *testing.T) {
	for _, tc := range []struct {
		data string
		size int64
		ok   bool
	}{{"abc", 3, true}, {"abcd", 3, false}, {"ab", 3, false}, {"", 0, true}} {
		_, err := io.Copy(io.Discard, &exactReader{r: strings.NewReader(tc.data), left: tc.size, name: "m"})
		if (err == nil) != tc.ok {
			t.Errorf("%q as %d bytes: %v", tc.data, tc.size, err)
		}
	}
}
