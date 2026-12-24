package koly

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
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

func TestHFSLookup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hfs.dmg")
	if err := os.WriteFile(path, SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}
	img, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	vol, err := img.Volume()
	if err != nil {
		t.Fatal(err)
	}
	if vol.hfs == nil || vol.hfs.kids == nil {
		t.Fatal("HFS children were not indexed")
	}
	ents, err := vol.ReadDir("/Sample.app/Contents")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range ents {
		names[e.Name] = true
	}
	for _, want := range []string{"Info.plist", "link", "hard-a", "hard-b", "packed.txt"} {
		if !names[want] {
			t.Fatalf("missing %s in %v", want, names)
		}
	}
	plist, err := vol.ReadFile("/sample.app/contents/info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plist, []byte("com.example.sample")) {
		t.Fatalf("case-insensitive plist=%q", plist)
	}
	if _, err := vol.Lstat("/Sample.app/Contents/missing"); err == nil {
		t.Fatal("missing path resolved")
	}
}

func TestHFSIndexedTree(t *testing.T) {
	v := &hfsVolume{nodes: map[uint32]*hfsNode{}}
	v.nodes[hfsRootID] = &hfsNode{id: hfsRootID, parent: 1, name: "/", dir: true, mode: 0040755, nlink: 1}
	id := uint32(16)
	var paths []string
	for d := 0; d < 20; d++ {
		dirID := id
		id++
		dir := fmt.Sprintf("Dir%02d", d)
		v.nodes[dirID] = &hfsNode{id: dirID, parent: hfsRootID, name: dir, dir: true, mode: 0040755, nlink: 1}
		for f := 0; f < 25; f++ {
			name := fmt.Sprintf("File%02d", f)
			v.nodes[id] = &hfsNode{id: id, parent: dirID, name: name, mode: 0100644, nlink: 1}
			paths = append(paths, "/"+dir+"/"+name)
			id++
		}
	}
	v.resolveHardLinks()
	v.indexChildren()
	if len(v.children(hfsRootID)) != 20 {
		t.Fatalf("root children=%d", len(v.children(hfsRootID)))
	}
	for _, p := range paths {
		n, err := v.lookup(p)
		if err != nil {
			t.Fatal(err)
		}
		if n.name != path.Base(p) {
			t.Fatalf("%s -> %s", p, n.name)
		}
		folded := "/" + strings.ToLower(p[1:])
		got, err := v.lookup(folded)
		if err != nil {
			t.Fatalf("case-insensitive %s: %v", folded, err)
		}
		if got != n {
			t.Fatalf("case-insensitive %s resolved to %s", folded, got.name)
		}
	}
}

func TestUDIFManyRuns(t *testing.T) {
	disk := SampleHFSDisk()
	path := filepath.Join(t.TempDir(), "runs.dmg")
	if err := os.WriteFile(path, wrapUDIFRuns(disk, chunkZlib, 8), 0644); err != nil {
		t.Fatal(err)
	}
	img, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	if n := runCount(img); n <= 32 {
		t.Fatalf("runs=%d, want more than 32", n)
	}
	got, err := img.ReadFull(0, len(disk))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, disk) {
		t.Fatal("first pass mismatch")
	}
	cached := len(img.cache)
	if cached <= 32 {
		t.Fatalf("cached runs=%d, want more than 32", cached)
	}
	got, err = img.ReadFull(0, len(disk))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, disk) {
		t.Fatal("second pass mismatch")
	}
	if len(img.cache) != cached {
		t.Fatalf("cache grew from %d to %d", cached, len(img.cache))
	}
	vol, err := img.Volume()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vol.ReadFile("/Sample.app/Contents/Info.plist"); err != nil {
		t.Fatal(err)
	}
}

func runCount(img *Image) int {
	n := 0
	for _, tab := range img.tables {
		n += len(tab.runs)
	}
	return n
}

func TestSamplePkgImage(t *testing.T) {
	payload := bytes.Repeat([]byte("pkg-bytes-"), 500) // larger than one 4 KiB block
	for _, fs := range []string{"hfs", "apfs"} {
		path := filepath.Join(t.TempDir(), fs+".dmg")
		if err := os.WriteFile(path, SamplePkgImage(fs, "Vendor.pkg", payload), 0644); err != nil {
			t.Fatal(err)
		}
		img, err := Open(path)
		if err != nil {
			t.Fatalf("%s open: %v", fs, err)
		}
		vol, err := img.Volume()
		if err != nil {
			img.Close()
			t.Fatalf("%s volume: %v", fs, err)
		}
		apps, err := vol.Apps()
		if err != nil {
			img.Close()
			t.Fatal(err)
		}
		if len(apps) != 0 {
			img.Close()
			t.Fatalf("%s apps=%v", fs, apps)
		}
		pkgs, err := vol.Pkgs()
		if err != nil {
			img.Close()
			t.Fatal(err)
		}
		if len(pkgs) != 1 || pkgs[0] != "/Vendor.pkg" {
			img.Close()
			t.Fatalf("%s pkgs=%v", fs, pkgs)
		}
		got, err := vol.ReadFile("/Vendor.pkg")
		img.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("%s pkg bytes %d want %d", fs, len(got), len(payload))
		}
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
