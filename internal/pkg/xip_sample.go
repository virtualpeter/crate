package pkg

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/virtualpeter/c1p0"
	"github.com/virtualpeter/pbzx"
)

// WriteSampleXIP writes a tiny generated .xip containing Sample.app.
func WriteSampleXIP(dest string) error {
	dir, err := os.MkdirTemp("", "crate-xip-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app := filepath.Join(dir, "Sample.app", "Contents")
	if err := os.MkdirAll(filepath.Join(app, "MacOS"), 0755); err != nil {
		return err
	}
	plist := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.example.sample</string>
<key>CFBundleShortVersionString</key><string>1.2.3</string>
<key>CFBundleVersion</key><string>123</string>
</dict></plist>
`)
	if err := os.WriteFile(filepath.Join(app, "Info.plist"), plist, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(app, "MacOS", "Sample"), []byte("#!/bin/sh\n"), 0755); err != nil {
		return err
	}
	if err := os.Link(filepath.Join(app, "MacOS", "Sample"), filepath.Join(app, "MacOS", "SampleLink")); err != nil {
		return err
	}
	if err := os.Symlink("Sample", filepath.Join(app, "MacOS", "Current")); err != nil {
		return err
	}
	var cpio bytes.Buffer
	if _, _, err := c1p0.CreatePackageArchive(dir, &cpio); err != nil {
		return err
	}
	var packed bytes.Buffer
	w, err := pbzx.NewWriter(&packed)
	if err != nil {
		return err
	}
	if _, err := w.Write(cpio.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	meta := []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>UncompressedSize</key><integer>%d</integer>
<key>Version</key><integer>1</integer>
</dict></plist>
`, cpio.Len()))
	return writeXIP(dest, meta, packed.Bytes())
}

func writeXIP(dest string, metadata, content []byte) error {
	metaSum := sha1.Sum(metadata)
	contentSum := sha1.Sum(content)
	var toc bytes.Buffer
	toc.WriteString(`<?xml version="1.0" encoding="UTF-8"?><xar><toc>`)
	fmt.Fprintf(&toc, `<creation-time>%s</creation-time>`, time.Now().UTC().Format("2006-01-02T15:04:05"))
	toc.WriteString(`<checksum style="sha1"><offset>0</offset><size>20</size></checksum>`)
	fmt.Fprintf(&toc, `<file id="1"><name>Content</name><type>file</type><data><length>%d</length><offset>20</offset><size>%d</size><encoding style="application/octet-stream"/><archived-checksum style="sha1">%x</archived-checksum><extracted-checksum style="sha1">%x</extracted-checksum></data></file>`,
		len(content), len(content), contentSum, contentSum)
	fmt.Fprintf(&toc, `<file id="2"><name>Metadata</name><type>file</type><data><length>%d</length><offset>%d</offset><size>%d</size><encoding style="application/octet-stream"/><archived-checksum style="sha1">%x</archived-checksum><extracted-checksum style="sha1">%x</extracted-checksum></data></file>`,
		len(metadata), 20+len(content), len(metadata), metaSum, metaSum)
	toc.WriteString(`</toc></xar>`)

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(toc.Bytes()); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	compressed := zbuf.Bytes()
	digest := sha1.Sum(compressed)

	var out bytes.Buffer
	hdr := make([]byte, 28)
	copy(hdr[:4], "xar!")
	binary.BigEndian.PutUint16(hdr[4:6], 28)
	binary.BigEndian.PutUint16(hdr[6:8], 1)
	binary.BigEndian.PutUint64(hdr[8:16], uint64(len(compressed)))
	binary.BigEndian.PutUint64(hdr[16:24], uint64(toc.Len()))
	binary.BigEndian.PutUint32(hdr[24:28], 1)
	out.Write(hdr)
	out.Write(compressed)
	out.Write(digest[:])
	out.Write(content)
	out.Write(metadata)
	return os.WriteFile(dest, out.Bytes(), 0644)
}
