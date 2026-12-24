package pkg

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/virtualpeter/koly"
)

func TestReadComponentPackageMeta(t *testing.T) {
	dir := t.TempDir()
	app := writeApp(t, []byte(mixedXML))
	pkgPath := filepath.Join(dir, "app.pkg")
	if err := Build(BuildConfig{
		App: app, Identifier: "com.example.test", Version: "1.2.3",
		InstallLocation: "/Applications", OutputPath: pkgPath,
	}); err != nil {
		t.Fatal(err)
	}
	meta, err := ReadPackageMeta(pkgPath)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Identifier != "com.example.test" || meta.Version != "1.2.3" {
		t.Fatalf("meta=%+v", meta)
	}
}

func TestReadDistributionPackageMeta(t *testing.T) {
	raw := santaDistribution()
	pkgBytes := writeTestXAR(t, map[string][]byte{
		"Distribution":        []byte(raw),
		"app.pkg/PackageInfo": []byte(`<pkg-info identifier="com.northpolesec.santa" version="2026.11.270"/>`),
		"app.pkg/Bom":         []byte("BOM"),
		"app.pkg/Payload":     []byte("payload"),
	})
	meta, err := parsePackageMeta("santa.pkg", pkgBytes)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Identifier != "com.northpolesec.santa" || meta.Version != "2026.11" {
		t.Fatalf("meta=%+v", meta)
	}
}

func TestReadPackageMetaFromDMG(t *testing.T) {
	dir := t.TempDir()
	app := writeApp(t, []byte(mixedXML))
	pkgPath := filepath.Join(dir, "Vendor.pkg")
	if err := Build(BuildConfig{
		App: app, Identifier: "com.example.vendor", Version: "9.8.7",
		InstallLocation: "/Applications", OutputPath: pkgPath,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "Vendor.dmg")
	if err := os.WriteFile(image, koly.SamplePkgImage("hfs", "Vendor.pkg", data), 0644); err != nil {
		t.Fatal(err)
	}
	meta, err := ReadPackageMeta(image + ":Vendor.pkg")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Identifier != "com.example.vendor" || meta.Version != "9.8.7" {
		t.Fatalf("meta=%+v", meta)
	}
}

func TestReadPackageMetaMissingVersion(t *testing.T) {
	pkgBytes := writeTestXAR(t, map[string][]byte{
		"PackageInfo": []byte(`<pkg-info identifier="com.example.none"/>`),
		"Bom":         []byte("BOM"),
		"Payload":     []byte("payload"),
	})
	if _, err := parsePackageMeta("none.pkg", pkgBytes); err == nil {
		t.Fatal("missing version accepted")
	}
}

func santaDistribution() string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<installer-gui-script minSpecVersion="1">
    <title>Santa</title>
    <pkg-ref id="com.northpolesec.santa" version="2026.11.270" installKBytes="146768" updateKBytes="0">#app.pkg</pkg-ref>
    <pkg-ref id="com.northpolesec.santa">
        <bundle-version>
            <bundle CFBundleShortVersionString="2026.11" CFBundleVersion="2026.11.270" id="com.northpolesec.santa" path="var/db/santa/migration/Santa.app"/>
        </bundle-version>
    </pkg-ref>
    <product version="2026.11"/>
</installer-gui-script>`
}

func writeTestXAR(t *testing.T, members map[string][]byte) []byte {
	t.Helper()
	type rec struct {
		name string
		data []byte
		off  int
	}
	var recs []rec
	heap := []byte{}
	for name, data := range members {
		recs = append(recs, rec{name: name, data: data, off: len(heap)})
		heap = append(heap, data...)
	}
	var toc bytes.Buffer
	toc.WriteString(`<?xml version="1.0"?><xar><toc>`)
	for _, r := range recs {
		toc.WriteString(`<file><name>`)
		toc.WriteString(r.name)
		toc.WriteString(`</name><type>file</type><data>`)
		toc.WriteString(`<length>`)
		toc.WriteString(itoa(len(r.data)))
		toc.WriteString(`</length><offset>`)
		toc.WriteString(itoa(r.off))
		toc.WriteString(`</offset><size>`)
		toc.WriteString(itoa(len(r.data)))
		toc.WriteString(`</size><encoding style="application/octet-stream"/></data></file>`)
	}
	toc.WriteString(`</toc></xar>`)
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(toc.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	compressed := zbuf.Bytes()
	hdr := make([]byte, 28)
	copy(hdr, "xar!")
	binary.BigEndian.PutUint16(hdr[4:], 28)
	binary.BigEndian.PutUint16(hdr[6:], 1)
	binary.BigEndian.PutUint64(hdr[8:], uint64(len(compressed)))
	binary.BigEndian.PutUint64(hdr[16:], uint64(toc.Len()))
	out := append(hdr, compressed...)
	return append(out, heap...)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
