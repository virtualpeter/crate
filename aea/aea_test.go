package aea

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestSampleArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSigned(path, SampleArchive(), nil, nil, WriteOptions{SegmentSize: 256}); err != nil {
		t.Fatal(err)
	}
	a, err := Open(path)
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
	if !bytes.Contains(data, []byte("com.example.sample")) {
		t.Fatalf("plist %q", data)
	}
	target, err := a.Readlink("/Sample.app/Contents/MacOS/Current")
	if err != nil || target != "Sample" {
		t.Fatalf("symlink %q %v", target, err)
	}
	attrs, err := a.Xattrs("/Sample.app/Contents/MacOS/Sample")
	if err != nil {
		t.Fatal(err)
	}
	if string(attrs["com.example.note"]) != "aea" {
		t.Fatalf("xattrs %#v", attrs)
	}
	link, err := a.ReadFile("/Sample.app/Contents/MacOS/SampleLink")
	if err != nil {
		t.Fatal(err)
	}
	if string(link) != "#!/bin/sh\n" {
		t.Fatalf("hardlink %q", link)
	}
	if err := a.Verify(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "Sample.app")
	if err := a.Extract("/Sample.app", out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "Contents", "MacOS", "Sample")); err != nil {
		t.Fatal(err)
	}
}

func TestReadAcrossSegments(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefghij"), 80)
	var raw []byte
	raw = AppendDir(raw, "Sample.app", 0755|0x4000)
	raw = AppendFile(raw, "Sample.app/big", 0644|0x8000, payload, nil)
	path := filepath.Join(t.TempDir(), "span.aea")
	if err := WriteSigned(path, raw, nil, nil, WriteOptions{SegmentSize: 64, SegmentsPerCluster: 4}); err != nil {
		t.Fatal(err)
	}
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	got, err := a.ReadFile("/Sample.app/big")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("read %d bytes, want %d", len(got), len(payload))
	}
}

func TestSpill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSigned(path, SampleArchive(), nil, nil, WriteOptions{SegmentSize: 256}); err != nil {
		t.Fatal(err)
	}
	a, err := Open(path)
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
	spillPath := a.payloadPath
	if spillPath == "" {
		t.Fatal("spill did not create a temp file")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(spillPath); !os.IsNotExist(err) {
		t.Fatalf("temp payload still present: %v", err)
	}
}

func TestSpillReverseReads(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefghij"), 80)
	var raw []byte
	raw = AppendDir(raw, "Sample.app", 0755|0x4000)
	raw = AppendFile(raw, "Sample.app/big", 0644|0x8000, payload, nil)
	raw = AppendFile(raw, "Sample.app/small", 0644|0x8000, []byte("xyz"), nil)
	path := filepath.Join(t.TempDir(), "span.aea")
	if err := WriteSigned(path, raw, nil, nil, WriteOptions{SegmentSize: 64, SegmentsPerCluster: 4}); err != nil {
		t.Fatal(err)
	}
	a, err := OpenSpill(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	type file struct {
		name string
		off  int64
		data []byte
	}
	var files []file
	for name, e := range a.entries {
		if !e.info.Mode.IsRegular() {
			continue
		}
		data, err := a.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file{name: name, off: e.dataOff, data: data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].off > files[j].off })
	for _, f := range files {
		got, err := a.ReadFile(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, f.data) {
			t.Fatalf("%s: reverse read mismatch", f.name)
		}
	}
	got, err := a.ReadFile("/Sample.app/big")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("spilled span read %d bytes, want %d", len(got), len(payload))
	}
}

func TestRejectTamperedHMAC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Sample.aea")
	if err := WriteSigned(path, SampleArchive(), nil, nil, WriteOptions{SegmentSize: 256}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("opened a tampered archive")
	}
}

func TestParseAAFields(t *testing.T) {
	raw := SampleArchive()
	off := 0
	n := 0
	for off < len(raw) {
		_, used, err := parseAAEntry(raw[off:])
		if err != nil {
			t.Fatal(err)
		}
		off += used
		n++
	}
	if n != 7 {
		t.Fatalf("entries=%d", n)
	}
}
