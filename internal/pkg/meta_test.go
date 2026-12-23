package pkg

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/virtualpeter/gobom"
)

func TestParseOwnerAndMode(t *testing.T) {
	uid, gid, err := ParseOwner("root:admin")
	if err != nil || uid != 0 || gid != 80 {
		t.Fatalf("root:admin = %d/%d, %v", uid, gid, err)
	}
	uid, gid, err = ParseOwner("0:80")
	if err != nil || uid != 0 || gid != 80 {
		t.Fatalf("0:80 = %d/%d, %v", uid, gid, err)
	}
	if _, _, err := ParseOwner("root:wheel"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseOwner("nobody:wheel"); err == nil {
		t.Fatal("accepted unknown user")
	}
	if _, err := ParseMode("755"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseMode("4755"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseMode("89"); err == nil {
		t.Fatal("accepted a short mode")
	}
}

func TestPackageMetadata(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	app := writeApp(t, []byte(mixedXML))
	exe := filepath.Join(app, "Contents", "MacOS", "Sample")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(app, "Contents", "Info.plist")
	if err := os.Chmod(plist, 0600); err != nil {
		t.Fatal(err)
	}
	note := "com.example.note"
	if runtime.GOOS == "linux" {
		note = "user.note"
	}
	if err := setXattrForTest(plist, note, []byte("host")); err != nil {
		t.Skip(err)
	}
	lib := filepath.Join(root, "LibraryRoot")
	if err := os.MkdirAll(filepath.Join(lib, "LaunchDaemons"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "LaunchDaemons", "org.example.plist"), []byte("plist"), 0644); err != nil {
		t.Fatal(err)
	}

	build := func(cfg BuildConfig) (map[string]gobom.BOMEntry, map[string]string, []string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "meta.pkg")
		cfg.OutputPath = out
		cfg.Identifier = "org.example.Sample"
		cfg.Version = "1.0.0"
		if err := Build(cfg); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		bom, err := gobom.ReadBOM(writeTemp(t, readXARMember(t, data, "Bom")))
		if err != nil {
			t.Fatal(err)
		}
		entries := make(map[string]gobom.BOMEntry, len(bom))
		for _, e := range bom {
			entries[e.Path] = e
		}
		owners, names := cpioMeta(t, readXARMember(t, data, "Payload"))
		return entries, owners, names
	}

	sources := []Source{
		{Kind: SourceApp, Src: app, Dest: "/Applications"},
		{Kind: SourceInputDir, Src: lib, Dest: "/Library"},
	}

	bom, owners, _ := build(BuildConfig{Sources: sources, NoXattrs: true})
	if e := bom["./Applications/TestApp.app/Contents/Info.plist"]; e.UID != 0 || e.GID != 0 {
		t.Errorf("default owner %d/%d, want 0/0", e.UID, e.GID)
	}
	if owners["./Applications/TestApp.app/Contents/Info.plist"] != "000000000000" {
		t.Errorf("default CPIO owner %s", owners["./Applications/TestApp.app/Contents/Info.plist"])
	}

	bom, owners, _ = build(BuildConfig{Sources: sources, Owner: "root:admin", NoXattrs: true})
	if e := bom["./Applications/TestApp.app"]; e.UID != 0 || e.GID != 80 {
		t.Errorf("admin owner %d/%d, want 0/80", e.UID, e.GID)
	}
	if owners["./Applications/TestApp.app"] != "000000000120" {
		t.Errorf("admin CPIO owner %s", owners["./Applications/TestApp.app"])
	}
	for _, path := range []string{".", "./Applications", "./Library"} {
		if e := bom[path]; e.Mode != 0o40755 || e.UID != 0 || e.GID != 80 {
			t.Errorf("%s mode=%o owner=%d/%d, want 40755 0/80", path, e.Mode, e.UID, e.GID)
		}
	}

	bom, _, names := build(BuildConfig{
		Sources: []Source{{
			Kind: SourceApp, Src: app, Dest: "/Applications",
			Owner: "root:admin", FileMode: "644", DirMode: "755",
		}},
		Metadata: []MetaRule{{
			Path: "/Applications/TestApp.app/Contents/MacOS/Sample", Mode: "755", Owner: "root:wheel",
		}, {
			Path: "/Applications/TestApp.app/Contents/Info.plist", Xattrs: map[string]string{}, XattrsSet: true,
		}},
	})
	if e := bom["./Applications/TestApp.app"]; e.Mode != 0o40755 || e.GID != 80 {
		t.Errorf("app dir mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	if e := bom["./Applications/TestApp.app/Contents/Info.plist"]; e.Mode != 0o100644 || e.GID != 80 {
		t.Errorf("plist mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	if e := bom["./Applications/TestApp.app/Contents/MacOS/Sample"]; e.Mode != 0o100755 || e.UID != 0 || e.GID != 0 {
		t.Errorf("executable mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	for _, name := range names {
		if strings.Contains(name, "._Info.plist") {
			t.Errorf("stripped xattrs still wrote %s", name)
		}
	}

	bom, _, _ = build(BuildConfig{
		Sources: sources, NoXattrs: true,
		Metadata: []MetaRule{{Path: "/Applications", Mode: "755", Owner: "root:admin"}},
	})
	if e := bom["./Applications"]; e.Mode != 0o40755 || e.GID != 80 {
		t.Errorf("metadata on ./Applications: mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	if err := Build(BuildConfig{
		Sources: sources, OutputPath: filepath.Join(t.TempDir(), "missing.pkg"),
		Identifier: "org.example.Sample", Version: "1",
		Metadata: []MetaRule{{Path: "/no/such/file", Mode: "644"}},
	}); err == nil {
		t.Fatal("accepted metadata for a missing path")
	}
}

func cpioMeta(t *testing.T, payload []byte) (map[string]string, []string) {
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
	owners := make(map[string]string)
	var names []string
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
		if name == "TRAILER!!!" {
			break
		}
		owners[name] = string(raw[24:36])
		names = append(names, name)
		raw = raw[76+nameSize+fileSize:]
	}
	return owners, names
}
