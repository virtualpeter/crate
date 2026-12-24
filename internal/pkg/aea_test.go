package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSampleAEA(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSampleAEA(archive); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAEA(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	apps, err := a.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0] != "/Sample.app" {
		t.Fatalf("apps=%v", apps)
	}
	data, err := a.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	info, err := ParseInfoPlistBytes(data)
	if err != nil || info.Identifier != "com.example.sample" {
		t.Fatalf("plist %+v %v", info, err)
	}
	ver, err := AppVersion(archive)
	if err != nil || ver != "1.2.3" {
		t.Fatalf("version %q %v", ver, err)
	}
}

func TestSampleAEABuild(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Sample.aea")
	if err := WriteSampleAEA(archive); err != nil {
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

func TestAEASpill(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSampleAEA(archive); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAEA(archive)
	if err != nil {
		t.Fatal(err)
	}
	before, err := a.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Spill(); err != nil {
		t.Fatal(err)
	}
	after, err := a.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("spilled Info.plist differs from the segment-cache read")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveSessionSharesAEA(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSampleAEA(archive); err != nil {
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
	a, err := sess.aeas.archive(archive)
	if err != nil {
		t.Fatal(err)
	}
	before, err := a.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Spill(); err != nil {
		t.Fatal(err)
	}
	after, err := a.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("session Info.plist changed after Spill")
	}
	out := filepath.Join(t.TempDir(), "sample.pkg")
	if err := sess.Build(BuildConfig{
		App: archive, Identifier: info.Identifier, Version: "1.2.3", OutputPath: out,
	}); err != nil {
		t.Fatal(err)
	}
}
