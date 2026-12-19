package cmd

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func readXARMember(t *testing.T, pkgPath, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatal(err)
	}
	tocLen := binary.BigEndian.Uint64(b[8:16])
	zr, err := zlib.NewReader(bytes.NewReader(b[28 : 28+tocLen]))
	if err != nil {
		t.Fatal(err)
	}
	tocXML, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	_ = zr.Close()
	var doc struct {
		Files []struct {
			Name string `xml:"name"`
			Data struct {
				Offset   int64 `xml:"offset"`
				Length   int64 `xml:"length"`
				Encoding struct {
					Style string `xml:"style,attr"`
				} `xml:"encoding"`
			} `xml:"data"`
		} `xml:"toc>file"`
	}
	if err := xml.Unmarshal(tocXML, &doc); err != nil {
		t.Fatal(err)
	}
	heap := b[28+tocLen:]
	for _, f := range doc.Files {
		if f.Name != name {
			continue
		}
		raw := heap[f.Data.Offset : f.Data.Offset+f.Data.Length]
		if f.Data.Encoding.Style == "application/x-gzip" {
			mr, err := zlib.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			out, err := io.ReadAll(mr)
			if err != nil {
				t.Fatal(err)
			}
			_ = mr.Close()
			return out
		}
		return raw
	}
	t.Fatalf("XAR %s missing member %s", pkgPath, name)
	return nil
}

func TestAppFlags(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	app := filepath.Join(t.TempDir(), "Sample.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.Sample</string>` +
		`<key>CFBundleShortVersionString</key><string>2.5</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"defaults": {nil, `identifier="org.example.Sample" postinstall-action="none" version="2.5.0"`},
		// 1.0.0 is also the flag's default value; setting it explicitly must win.
		"explicit": {[]string{"--version", "1.0.0", "--id", "org.example.override"}, `identifier="org.example.override" postinstall-action="none" version="1.0.0"`},
	} {
		out := filepath.Join(t.TempDir(), "app.pkg")
		if err := BuildCommand(append([]string{"--app", app, "--output", out}, tc.args...)); err != nil {
			t.Fatal(err)
		}
		data := readXARMember(t, out, "PackageInfo")
		if !bytes.Contains(data, []byte(tc.want)) || !bytes.Contains(data, []byte(`install-location="/Applications"`)) {
			t.Errorf("%s: PackageInfo lacks %s:\n%s", name, tc.want, data)
		}
	}
}
