package cmd

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/virtualpeter/gobom"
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

func TestCompressionFlags(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	build := func(args ...string) (string, error) {
		out := filepath.Join(t.TempDir(), "x.pkg")
		return out, BuildCommand(append([]string{"--inputdir", dir, "--id", "com.example.x", "--output", out}, args...))
	}
	for _, tc := range []struct {
		args  []string
		pbzx  bool
		minOS string
	}{
		{nil, false, ""},
		{[]string{"--compression", "gzip"}, false, ""},
		{[]string{"--compression", "pbzx"}, true, `minimumSystemVersion="12.0"`},
		{[]string{"--compression", "latest", "--min-os-version", "26.0"}, true, `minimumSystemVersion="26.0"`},
	} {
		out, err := build(tc.args...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := bytes.HasPrefix(readXARMember(t, out, "Payload"), []byte("pbzx")); got != tc.pbzx {
			t.Errorf("%v: pbzx payload is %v", tc.args, got)
		}
		if !bytes.Contains(readXARMember(t, out, "PackageInfo"), []byte(tc.minOS)) {
			t.Errorf("%v: PackageInfo lacks %s", tc.args, tc.minOS)
		}
	}
	for _, args := range [][]string{
		{"--compression", "zstd"},
		{"--compression", "pbzx", "--min-os-version", "10.9"},
	} {
		if _, err := build(args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestManifest(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	dir := t.TempDir()
	app := filepath.Join(dir, "build", "Sample.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.Sample</string>` +
		`<key>CFBundleShortVersionString</key><string>2.5</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "crate.json")
	write := func(s string) {
		if err := os.WriteFile(manifest, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{
		"$comment": "relative paths are from this file",
		"org.example.receipt": {
			"app": "build/Sample.app",
			"output": "dist/Sample.pkg",
			"version": "3.1",
			"postinstall-action": "logout",
			"relocatable": true,
			"version-checked": false,
			"bundle-overwrite": "update"
		}
	}`)
	if err := os.Mkdir(filepath.Join(dir, "dist"), 0755); err != nil {
		t.Fatal(err)
	}
	// Flags on the command line win over the manifest.
	if err := BuildCommand([]string{"--config", manifest, "--version", "3.2", "--auth", "none"}); err != nil {
		t.Fatal(err)
	}
	info := string(readXARMember(t, filepath.Join(dir, "dist", "Sample.pkg"), "PackageInfo"))
	for _, want := range []string{
		`identifier="org.example.receipt"`, `version="3.2"`, `postinstall-action="logout"`, `auth="none"`,
		`install-location="/Applications"`, "<bundle-version></bundle-version>",
		"<update-bundle>\n        <bundle id=\"org.example.Sample\"></bundle>",
		"<relocate>\n        <bundle id=\"org.example.Sample\"></bundle>",
	} {
		if !strings.Contains(info, want) {
			t.Errorf("PackageInfo lacks %s:\n%s", want, info)
		}
	}

	// A CLI source key replaces only that key; other manifest sources stay.
	otherApp := filepath.Join(dir, "build", "Other.app")
	if err := os.MkdirAll(filepath.Join(otherApp, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherApp, "Contents", "Info.plist"), []byte(strings.Replace(plist, "org.example.Sample", "org.example.Other", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "other.pkg")
	if err := BuildCommand([]string{"--config", manifest, "--app", otherApp, "--output", out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readXARMember(t, out, "PackageInfo")), `identifier="org.example.receipt"`) {
		t.Error("command-line --app dropped the manifest package id")
	}

	helper := filepath.Join(dir, "helper")
	if err := os.WriteFile(helper, []byte("helper"), 0755); err != nil {
		t.Fatal(err)
	}
	write(`{
		"org.example.receipt": {
			"app": "build/Sample.app",
			"output": "dist/Sample.pkg",
			"version": "3.1"
		},
		"org.example.helper": {
			"binary": "helper",
			"version": "1.2.3"
		}
	}`)
	if err := BuildCommand([]string{"--config", manifest}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "Sample.pkg")); err != nil {
		t.Fatal(err)
	}
	helperPkg := filepath.Join(dir, "org.example.helper-1.2.3.pkg")
	if !strings.Contains(string(readXARMember(t, helperPkg, "PackageInfo")), `identifier="org.example.helper"`) {
		t.Fatal("multi-package config did not write the helper package")
	}
	if err := BuildCommand([]string{"--config", manifest, "--id", "org.example.helper", "--version", "9.9"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readXARMember(t, filepath.Join(dir, "org.example.helper-9.9.pkg"), "PackageInfo")), `version="9.9"`) {
		t.Fatal("--config --id did not build only the selected package with the CLI version")
	}
	if err := BuildCommand([]string{"--config", manifest, "--output", "nope.pkg"}); err == nil {
		t.Fatal("multi-package config accepted --output without --id")
	}

	for name, bad := range map[string]string{
		"flat":        `{"app": "build/Sample.app", "id": "org.example.receipt"}`,
		"unknown key": `{"org.example.receipt": {"identifier": "x"}}`,
		"nested id":   `{"org.example.receipt": {"id": "org.example.receipt", "app": "build/Sample.app"}}`,
		"bad bool":    `{"org.example.receipt": {"app": "build/Sample.app", "relocatable": "maybe"}}`,
		"bad value":   `{"org.example.receipt": {"app": "build/Sample.app", "postinstall-action": "reboot"}}`,
		"nested":      `{"org.example.receipt": {"config": "other.json"}}`,
		"not json":    `id = x`,
		"two objects": `{} {}`,
		"empty":       `{"$comment": "none"}`,
	} {
		write(bad)
		if err := BuildCommand([]string{"--config", manifest}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAssembledAndWrite(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	dir := t.TempDir()
	app := filepath.Join(dir, "Sample.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.Sample</string>` +
		`<key>CFBundleShortVersionString</key><string>2.5</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "LibraryRoot")
	if err := os.MkdirAll(filepath.Join(lib, "LaunchDaemons"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "LaunchDaemons", "org.example.plist"), []byte("plist"), 0644); err != nil {
		t.Fatal(err)
	}
	paths := filepath.Join(dir, "myapp.paths")
	if err := os.WriteFile(paths, []byte("/opt/sample/bin\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "mixed.pkg")
	if err := BuildCommand([]string{
		"--app", "/Applications==" + app,
		"--inputdir", "/Library==" + lib,
		"--file", "/private/etc/paths.d/sample==" + paths,
		"--id", "org.example.Sample",
		"--output", out,
	}); err != nil {
		t.Fatal(err)
	}
	info := string(readXARMember(t, out, "PackageInfo"))
	if !strings.Contains(info, `install-location="/"`) || !strings.Contains(info, `path="./Applications/Sample.app"`) {
		t.Fatalf("assembled PackageInfo:\n%s", info)
	}

	if err := BuildCommand([]string{"--file", paths, "--id", "org.example.file", "--output", filepath.Join(dir, "bad.pkg")}); err == nil {
		t.Fatal("accepted --file without dest==src")
	}
	if err := BuildCommand([]string{"--app", app, "--file", "/private/etc/paths.d/sample==" + paths, "--location", "/Applications", "--id", "org.example.Sample", "--output", filepath.Join(dir, "loc.pkg")}); err == nil {
		t.Fatal("accepted --location on an assembled build")
	}

	cfg := filepath.Join(dir, "written.json")
	if err := BuildCommand([]string{"--app", app, "--write=" + cfg}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"org.example.Sample"`) || !strings.Contains(string(data), app) {
		t.Fatalf("written config:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "org.example.Sample-2.5.0.pkg")); err == nil {
		t.Fatal("--write built a package")
	}
}

func TestOwnerAndMetadata(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	dir := t.TempDir()
	app := filepath.Join(dir, "Sample.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.Sample</string>` +
		`<key>CFBundleShortVersionString</key><string>2.5</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(app, "Contents", "MacOS", "Sample")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "admin.pkg")
	if err := BuildCommand([]string{"--app", "/Applications==" + app, "--id", "org.example.Sample", "--owner", "root:admin", "--output", out, "--no-xattrs"}); err != nil {
		t.Fatal(err)
	}
	bom, err := gobom.ReadBOM(writeBOM(t, readXARMember(t, out, "Bom")))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range bom {
		switch e.Path {
		case ".", "./Applications":
			if e.Mode != 0 || e.UID != 0 || e.GID != 0 {
				t.Errorf("%s preserved mode=%o owner=%d/%d", e.Path, e.Mode, e.UID, e.GID)
			}
		default:
			if e.UID != 0 || e.GID != 80 {
				t.Errorf("%s owner %d/%d, want 0/80", e.Path, e.UID, e.GID)
			}
		}
	}

	manifest := filepath.Join(dir, "crate.json")
	cfg := `{
		"org.example.Sample": {
			"app": {
				"src": "Sample.app",
				"dest": "/Applications",
				"owner": "root:admin",
				"file-mode": "644",
				"dir-mode": "755"
			},
			"metadata": [
				{"path": "/Applications/Sample.app/Contents/MacOS/Sample", "mode": "755", "owner": "root:wheel"}
			],
			"no-xattrs": true,
			"output": "meta.pkg"
		}
	}`
	if err := os.WriteFile(manifest, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	if err := BuildCommand([]string{"--config", manifest}); err != nil {
		t.Fatal(err)
	}
	bom, err = gobom.ReadBOM(writeBOM(t, readXARMember(t, filepath.Join(dir, "meta.pkg"), "Bom")))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]gobom.BOMEntry{}
	for _, e := range bom {
		got[e.Path] = e
	}
	if e := got["./Applications/Sample.app"]; e.Mode != 0o40755 || e.GID != 80 {
		t.Errorf("app dir mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	if e := got["./Applications/Sample.app/Contents/Info.plist"]; e.Mode != 0o100644 || e.GID != 80 {
		t.Errorf("plist mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}
	if e := got["./Applications/Sample.app/Contents/MacOS/Sample"]; e.Mode != 0o100755 || e.GID != 0 {
		t.Errorf("executable mode=%o owner=%d/%d", e.Mode, e.UID, e.GID)
	}

	written := filepath.Join(dir, "written.json")
	if err := BuildCommand([]string{"--config", manifest, "--write=" + written}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(written)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"file-mode": "644"`) || !strings.Contains(string(data), `"path": "/Applications/Sample.app/Contents/MacOS/Sample"`) {
		t.Fatalf("written config lost metadata:\n%s", data)
	}
	if err := BuildCommand([]string{"--app", app, "--owner", "nobody:wheel", "--id", "org.example.Sample", "--output", filepath.Join(dir, "bad.pkg")}); err == nil {
		t.Fatal("accepted unknown owner")
	}
}

func writeBOM(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Bom")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStatsFormatting(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1500: "1.5 kB", 832300773: "832.3 MB", 2360000000000: "2.4 TB"} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
	if got := memory(1 << 30); got != "1.0 GiB" {
		t.Errorf("memory = %q", got)
	}
	if got := duration(127 * time.Second); got != "2m7s" {
		t.Errorf("duration = %q", got)
	}
}
