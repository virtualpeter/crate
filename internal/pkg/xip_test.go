package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestSampleXIP(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.xip")
	if err := WriteSampleXIP(archive); err != nil {
		t.Fatal(err)
	}
	x, err := OpenXIP(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	apps, err := x.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0] != "/Sample.app" {
		t.Fatalf("apps=%v", apps)
	}
	data, err := x.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	info, err := ParseInfoPlistBytes(data)
	if err != nil || info.Identifier != "com.example.sample" {
		t.Fatalf("plist %+v %v", info, err)
	}
	target, err := x.Readlink("/Sample.app/Contents/MacOS/Current")
	if err != nil || target != "Sample" {
		t.Fatalf("symlink %q %v", target, err)
	}
	if err := x.Verify(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "Sample.app")
	if err := x.Extract("/Sample.app", out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "Contents", "MacOS", "Sample")); err != nil {
		t.Fatal(err)
	}
	ver, err := AppVersion(archive)
	if err != nil || ver != "1.2.3" {
		t.Fatalf("version %q %v", ver, err)
	}
}

func TestSampleXIPBuild(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Sample.xip")
	if err := WriteSampleXIP(archive); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "sample.pkg")
	if err := Build(BuildConfig{App: archive, OutputPath: out}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}

func TestXIPSpill(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.xip")
	if err := WriteSampleXIP(archive); err != nil {
		t.Fatal(err)
	}
	x, err := OpenXIP(archive)
	if err != nil {
		t.Fatal(err)
	}
	before, err := x.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Spill(); err != nil {
		t.Fatal(err)
	}
	after, err := x.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("spilled Info.plist differs from the chunk-cache read")
	}
	path := x.payloadPath
	if path == "" {
		t.Fatal("spill did not create a temp file")
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temp payload still present: %v", err)
	}
}

func TestXIPSpillReverseReads(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.xip")
	if err := WriteSampleXIP(archive); err != nil {
		t.Fatal(err)
	}
	x, err := OpenXIPSpill(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	type file struct {
		name string
		off  int64
		data []byte
	}
	var files []file
	for name, e := range x.entries {
		if !e.info.Mode.IsRegular() {
			continue
		}
		data, err := x.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file{name: name, off: e.dataOff, data: data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].off > files[j].off })
	for _, f := range files {
		got, err := x.ReadFile(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, f.data) {
			t.Fatalf("%s: reverse read mismatch", f.name)
		}
	}
}

func TestArchiveSessionSharesXIP(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.xip")
	if err := WriteSampleXIP(archive); err != nil {
		t.Fatal(err)
	}
	sess := NewArchiveSession()
	defer sess.Close()
	info, err := sess.ParseInfoPlist(archive)
	if err != nil {
		t.Fatal(err)
	}
	if info.Identifier != "com.example.sample" {
		t.Fatalf("id %q", info.Identifier)
	}
	x, err := sess.xips.archive(archive)
	if err != nil {
		t.Fatal(err)
	}
	if x.payload == nil {
		t.Fatal("session open did not spill the payload")
	}
	out := filepath.Join(t.TempDir(), "sample.pkg")
	if err := sess.Build(BuildConfig{
		App: archive, Identifier: info.Identifier, Version: "1.2.3", OutputPath: out,
	}); err != nil {
		t.Fatal(err)
	}
}
