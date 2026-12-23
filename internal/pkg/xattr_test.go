package pkg

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestQuarantineXattr(t *testing.T) {
	for _, name := range []string{"com.apple.quarantine", "quarantine", "user.quarantine", "COM.APPLE.QUARANTINE"} {
		if !QuarantineXattr(name) {
			t.Errorf("%s should be treated as quarantine", name)
		}
	}
	for _, name := range []string{"com.apple.provenance", "com.example.note", "user.note", ""} {
		if QuarantineXattr(name) {
			t.Errorf("%s should be kept", name)
		}
	}
}

func TestSkipXattr(t *testing.T) {
	for _, name := range []string{
		"com.apple.quarantine", "com.apple.provenance", "com.apple.macl",
		"com.apple.metadata:kMDItemWhereFroms", "com.apple.metadata:kMDItemDownloadedDate",
		"com.apple.lastuseddate#PS", "com.apple.TextEncoding",
		"com.apple.metadata:kMDLabel_abc", "com.apple.decmpfs", "com.apple.fs.symlink",
	} {
		if !SkipXattr(name) {
			t.Errorf("%s should be skipped", name)
		}
	}
	for _, name := range []string{
		"com.apple.FinderInfo", "com.apple.ResourceFork",
		"com.apple.cs.CodeDirectory", "com.apple.cs.CodeRequirements",
		"com.apple.cs.CodeSignature", "com.apple.application-instance",
		"com.apple.metadata:_kMDItemUserTags", "com.example.note", "user.note", "",
	} {
		if SkipXattr(name) {
			t.Errorf("%s should be kept", name)
		}
	}
}

func TestReadNodeAttrsDropsQuarantine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	note := "com.example.note"
	if runtime.GOOS == "linux" {
		note = "user.note"
	}
	if err := setXattrForTest(path, note, []byte("keep")); err != nil {
		t.Skip(err)
	}
	if runtime.GOOS == "darwin" {
		if err := setXattrForTest(path, "com.apple.quarantine", []byte("0081;00000000;Safari;")); err != nil {
			t.Fatal(err)
		}
	}
	side := encodeAppleDouble(map[string][]byte{
		"com.apple.quarantine": []byte("0081;sidecar;"),
		"com.apple.provenance": []byte{1, 2, 3},
		"com.example.sidecar":  []byte("from-sidecar"),
	})
	if err := os.WriteFile(filepath.Join(dir, "._file"), side, 0644); err != nil {
		t.Fatal(err)
	}
	attrs, err := readNodeAttrs(node{name: "./file", source: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := attrs["com.apple.quarantine"]; ok {
		t.Fatalf("quarantine survived: %#v", attrs)
	}
	if _, ok := attrs["com.apple.provenance"]; ok {
		t.Fatalf("provenance survived: %#v", attrs)
	}
	if string(attrs[note]) != "keep" {
		t.Fatalf("attrs %#v", attrs)
	}
	if string(attrs["com.example.sidecar"]) != "from-sidecar" {
		t.Fatalf("sidecar attr missing: %#v", attrs)
	}
}

func TestMetadataXattrsDropQuarantine(t *testing.T) {
	n := node{name: "./file"}
	applyFields(&n, metaFields{
		xattrs: map[string][]byte{
			"com.apple.quarantine": []byte("0081;meta;"),
			"com.apple.provenance": []byte{1, 2, 3},
			"com.apple.FinderInfo": append(make([]byte, 31), 1),
			"com.example.note":     []byte("keep"),
		},
		xattrsSet: true,
	})
	attrs, err := readNodeAttrs(n)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := attrs["com.apple.quarantine"]; ok {
		t.Fatalf("metadata quarantine survived: %#v", attrs)
	}
	if _, ok := attrs["com.apple.provenance"]; ok {
		t.Fatalf("metadata provenance survived: %#v", attrs)
	}
	if string(attrs["com.example.note"]) != "keep" {
		t.Fatalf("attrs %#v", attrs)
	}
	if len(attrs["com.apple.FinderInfo"]) != 32 {
		t.Fatalf("FinderInfo missing: %#v", attrs)
	}
}

func TestBuildOmitsQuarantineSidecar(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	side := encodeAppleDouble(map[string][]byte{
		"com.apple.quarantine":       []byte("0081;pkg;"),
		"com.apple.provenance":       []byte{1, 2, 3},
		"com.apple.cs.CodeDirectory": []byte("cd"),
		"com.example.note":           []byte("sidecar-value"),
	})
	if err := os.WriteFile(filepath.Join(root, "._hello"), side, 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "q.pkg")
	if err := Build(BuildConfig{
		InputDir: root, OutputPath: out,
		Identifier: "com.example.test", Version: "1.0.0", InstallLocation: "/usr/local",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	body := cpioFile(t, readXARMember(t, data, "Payload"), "./._hello")
	if body == nil {
		t.Fatal("payload missing sidecar for remaining attributes")
	}
	attrs, err := decodeAppleDouble(body)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := attrs["com.apple.quarantine"]; ok {
		t.Fatalf("packaged quarantine: %#v", attrs)
	}
	if _, ok := attrs["com.apple.provenance"]; ok {
		t.Fatalf("packaged provenance: %#v", attrs)
	}
	if string(attrs["com.example.note"]) != "sidecar-value" {
		t.Fatalf("attrs %#v", attrs)
	}
	if string(attrs["com.apple.cs.CodeDirectory"]) != "cd" {
		t.Fatalf("code signature missing: %#v", attrs)
	}

	only := t.TempDir()
	if err := os.WriteFile(filepath.Join(only, "hello"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(only, "._hello"), encodeAppleDouble(map[string][]byte{
		"com.apple.quarantine": []byte("0081;only;"),
	}), 0644); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(t.TempDir(), "only.pkg")
	if err := Build(BuildConfig{
		InputDir: only, OutputPath: plain,
		Identifier: "com.example.test", Version: "1.0.0", InstallLocation: "/usr/local",
	}); err != nil {
		t.Fatal(err)
	}
	plainData, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if body := cpioFile(t, readXARMember(t, plainData, "Payload"), "./._hello"); body != nil {
		attrs, err := decodeAppleDouble(body)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := attrs["com.apple.quarantine"]; ok {
			t.Fatalf("quarantine-only sidecar was packaged: %#v", attrs)
		}
	}
}

func TestStripExtractQuarantine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hello")
	if err := os.WriteFile(file, []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	side := filepath.Join(dir, "._hello")
	if err := os.WriteFile(side, encodeAppleDouble(map[string][]byte{
		"com.apple.quarantine": []byte("0081;extract;"),
		"com.apple.provenance": []byte{1, 2, 3},
		"com.example.note":     []byte("keep"),
	}), 0644); err != nil {
		t.Fatal(err)
	}
	if err := StripExtractSkippedXattrs(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(side)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := decodeAppleDouble(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := attrs["com.apple.quarantine"]; ok {
		t.Fatalf("extract sidecar still quarantined: %#v", attrs)
	}
	if _, ok := attrs["com.apple.provenance"]; ok {
		t.Fatalf("extract sidecar still has provenance: %#v", attrs)
	}
	if string(attrs["com.example.note"]) != "keep" {
		t.Fatalf("attrs %#v", attrs)
	}

	only := filepath.Join(dir, "._only")
	if err := os.WriteFile(filepath.Join(dir, "only"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(only, encodeAppleDouble(map[string][]byte{
		"com.apple.quarantine": []byte("0081;only;"),
	}), 0644); err != nil {
		t.Fatal(err)
	}
	if err := StripExtractSkippedXattrs(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(only); !os.IsNotExist(err) {
		t.Fatalf("quarantine-only sidecar remained: %v", err)
	}
}

func cpioFile(t *testing.T, payload []byte, want string) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	_ = zr.Close()
	for len(raw) >= 76 {
		if string(raw[:6]) != "070707" {
			t.Fatalf("bad odc magic %q", raw[:6])
		}
		nameSize, err := strconv.ParseUint(string(raw[59:65]), 8, 32)
		if err != nil {
			t.Fatal(err)
		}
		fileSize, err := strconv.ParseUint(string(raw[65:76]), 8, 64)
		if err != nil {
			t.Fatal(err)
		}
		name := string(raw[76 : 76+nameSize-1])
		body := raw[76+nameSize : 76+nameSize+fileSize]
		if name == "TRAILER!!!" {
			return nil
		}
		if name == want {
			return append([]byte(nil), body...)
		}
		raw = raw[76+nameSize+fileSize:]
	}
	return nil
}
