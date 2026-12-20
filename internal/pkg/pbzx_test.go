package pkg

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveCompression(t *testing.T) {
	for _, tc := range []struct {
		compression, minOS string
		pbzx               bool
		recorded           string
		fail               bool
	}{
		{"", "", false, "", false},
		{"legacy", "13.0", false, "13.0", false},
		{"gzip", "", false, "", false},
		{"pbzx", "", true, "12.0", false},
		{"pbzx", "26.0", true, "26.0", false},
		{"pbzx", "10.10", true, "10.10", false},
		{"pbzx", "10.9", false, "", true},
		{"latest", "", true, "12.0", false},
		{"latest", "26", true, "26", false},
		{"latest", "10.5", false, "10.5", false},
		{"latest", "10.10", true, "10.10", false},
		{"latest", "x", false, "", true},
		{"zstd", "", false, "", true},
	} {
		pbzx, recorded, err := resolveCompression(BuildConfig{Compression: tc.compression, MinOSVersion: tc.minOS})
		if (err != nil) != tc.fail || pbzx != tc.pbzx || recorded != tc.recorded {
			t.Errorf("%q %q: got %v %q %v", tc.compression, tc.minOS, pbzx, recorded, err)
		}
	}
}

func TestBuildPbzx(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	body := strings.Repeat("crate pbzx payload\n", 5000)
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "postinstall"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	build := func(compression, minOS string) []byte {
		out := filepath.Join(t.TempDir(), "test.pkg")
		if err := Build(BuildConfig{
			InputDir: root, ScriptsDir: scripts, OutputPath: out, NoXattrs: true,
			Identifier: "com.example.test", Version: "1.0.0", InstallLocation: "/usr/local",
			Compression: compression, MinOSVersion: minOS,
		}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	data := build("pbzx", "")
	payload := readXARMember(t, data, "Payload")
	if !bytes.HasPrefix(payload, []byte("pbzx")) || binary.BigEndian.Uint64(payload[4:]) != 16<<20 {
		t.Fatalf("payload header %x", payload[:12])
	}
	info := readXARMember(t, data, "PackageInfo")
	if !bytes.Contains(info, []byte(`minimumSystemVersion="12.0"`)) {
		t.Errorf("PackageInfo lacks the default minimum version:\n%s", info)
	}
	if !bytes.HasPrefix(readXARMember(t, data, "Scripts"), []byte{0x1f, 0x8b}) {
		t.Error("Scripts should stay gzip")
	}
	if xz, err := exec.LookPath("xz"); err == nil {
		var plain []byte
		chunks := payload[12:]
		for len(chunks) > 0 {
			size, stored := binary.BigEndian.Uint64(chunks), binary.BigEndian.Uint64(chunks[8:])
			chunk := chunks[16 : 16+stored]
			chunks = chunks[16+stored:]
			if size != stored {
				cmd := exec.Command(xz, "-dc")
				cmd.Stdin = bytes.NewReader(chunk)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("xz -dc: %v", err)
				}
				chunk = out
			}
			plain = append(plain, chunk...)
		}
		if !bytes.HasPrefix(plain, []byte("070707")) || !bytes.Contains(plain, []byte("./hello.txt")) || !bytes.Contains(plain, []byte(body)) {
			t.Error("decoded payload is not the expected odc archive")
		}
	}

	data = build("latest", "26.0")
	if !bytes.Contains(readXARMember(t, data, "PackageInfo"), []byte(`minimumSystemVersion="26.0"`)) {
		t.Error("explicit minimum version not recorded")
	}
	data = build("latest", "10.5")
	if !bytes.HasPrefix(readXARMember(t, data, "Payload"), []byte{0x1f, 0x8b}) {
		t.Error("latest before 10.10 should fall back to gzip")
	}
	if !bytes.Contains(readXARMember(t, data, "PackageInfo"), []byte(`minimumSystemVersion="10.5"`)) {
		t.Error("minimum version not recorded with gzip")
	}
	data = build("", "")
	if !bytes.HasPrefix(readXARMember(t, data, "Payload"), []byte{0x1f, 0x8b}) ||
		bytes.Contains(readXARMember(t, data, "PackageInfo"), []byte("minimumSystemVersion")) {
		t.Error("default build should be plain gzip with no minimum version")
	}
}
