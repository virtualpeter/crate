package koly

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGeneratedHFS(t *testing.T) {
	raw := SampleHFSDisk()
	for _, kind := range []uint32{chunkRaw, chunkZlib, chunkADC, chunkLZFSE, chunkLZMA} {
		t.Run(chunkName(kind), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hfs.dmg")
			if err := os.WriteFile(path, wrapUDIF(raw, kind), 0644); err != nil {
				t.Fatal(err)
			}
			checkSampleVolume(t, path)
		})
	}
}

func TestGeneratedAPFS(t *testing.T) {
	raw := SampleAPFSDisk()
	path := filepath.Join(t.TempDir(), "apfs.dmg")
	if err := os.WriteFile(path, wrapUDIF(raw, chunkZlib), 0644); err != nil {
		t.Fatal(err)
	}
	checkSampleVolume(t, path)
}

func TestVerifyGenerated(t *testing.T) {
	raw := SampleHFSDisk()
	for _, kind := range []uint32{chunkRaw, chunkZlib, chunkADC, chunkLZFSE, chunkLZMA} {
		t.Run(chunkName(kind), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hfs.dmg")
			if err := os.WriteFile(path, wrapUDIF(raw, kind), 0644); err != nil {
				t.Fatal(err)
			}
			if err := Verify(path); err != nil {
				t.Fatal(err)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "apfs.dmg")
	if err := os.WriteFile(path, wrapUDIF(SampleAPFSDisk(), chunkZlib), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyTruncated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "short.dmg")
	data := SampleImage("hfs")
	if err := os.WriteFile(path, data[:len(data)/2], 0644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path); err == nil {
		t.Fatal("truncated image verified")
	}
}

func TestRefuseEncrypted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "enc.dmg")
	data := make([]byte, 1024)
	copy(data, "encrcdsa")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("encrypted image opened")
	}
}

func checkSampleVolume(t *testing.T, path string) {
	t.Helper()
	img, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	vol, err := img.Volume()
	if err != nil {
		t.Fatal(err)
	}
	apps, err := vol.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0] != "/Sample.app" {
		t.Fatalf("apps=%v", apps)
	}
	plist, err := vol.ReadFile("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plist, []byte("com.example.sample")) {
		t.Fatalf("plist=%q", plist)
	}
	target, err := vol.Readlink("/Sample.app/Contents/link")
	if err != nil {
		t.Fatal(err)
	}
	if target != "Info.plist" {
		t.Fatalf("symlink=%q", target)
	}
	a, err := vol.ReadFile("/Sample.app/Contents/hard-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := vol.ReadFile("/Sample.app/Contents/hard-b")
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != "hard-linked" || string(b) != "hard-linked" {
		t.Fatalf("hard links %q %q", a, b)
	}
	ia, _ := vol.Lstat("/Sample.app/Contents/hard-a")
	ib, _ := vol.Lstat("/Sample.app/Contents/hard-b")
	if ia.LinkID == 0 || ia.LinkID != ib.LinkID {
		t.Fatalf("link ids %d %d", ia.LinkID, ib.LinkID)
	}
	attrs, err := vol.Xattrs("/Sample.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if string(attrs["com.example.note"]) != "hello-xattr" {
		t.Fatalf("xattrs=%v", attrs)
	}
	dec, err := vol.ReadFile("/Sample.app/Contents/packed.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(dec) != "uncompressed-decmpfs-payload" {
		t.Fatalf("decmpfs=%q", dec)
	}
	out := filepath.Join(t.TempDir(), "Sample.app")
	if err := vol.Extract("/Sample.app", out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plist) {
		t.Fatal("extracted plist mismatch")
	}
	link, err := os.Readlink(filepath.Join(out, "Contents", "link"))
	if err != nil || link != "Info.plist" {
		t.Fatalf("extracted symlink %q %v", link, err)
	}
}

func chunkName(kind uint32) string {
	switch kind {
	case chunkRaw:
		return "raw"
	case chunkZlib:
		return "zlib"
	case chunkADC:
		return "adc"
	case chunkLZFSE:
		return "lzfse"
	case chunkLZMA:
		return "xz"
	default:
		return "chunk"
	}
}
