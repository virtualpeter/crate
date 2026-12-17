//go:build compat

package main_test

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crate/internal/pkg"
	"github.com/virtualpeter/c1p0"
)

const (
	identifier = "org.example.crate.compat"
	version    = "1.2.3"
	location   = "/usr/local"
	linuxImage = "docker.io/library/golang:1.27"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
	return strings.TrimSpace(string(out))
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	check(t, err)
	return data
}

func podman(work string, args ...string) *exec.Cmd {
	opts := []string{"run", "--rm", "--pull=never", "--network=none", "-v", work + ":/work"}
	return exec.Command("podman", append(opts, args...)...)
}

func TestPackageCompatibility(t *testing.T) {
	work := t.TempDir()
	linux := os.Getenv("CRATE_TEST_LINUX") == "1"
	if linux {
		// Podman on macOS shares the project directory, but not necessarily $TMPDIR.
		src, err := os.Getwd()
		check(t, err)
		work, err = os.MkdirTemp(src, ".crate-compat-")
		check(t, err)
		t.Cleanup(func() { os.RemoveAll(work) })
		t.Log(run(t, podman(work, "-v", src+":/src:ro", "-w", "/src", "-e", "CGO_ENABLED=0",
			linuxImage, "sh", "-ec", "go version; go build -o /work/crate-linux .")))
	}
	cli := filepath.Join(work, "crate")
	run(t, exec.Command("go", "build", "-o", cli, "."))
	for _, name := range []string{"binary", "nested"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(work, name)
			root := filepath.Join(dir, "root")
			check(t, os.MkdirAll(root, 0755))
			check(t, os.WriteFile(filepath.Join(root, "hello"), []byte("#!/bin/sh\necho hello\n"), 0755))
			if name == "nested" {
				check(t, os.MkdirAll(filepath.Join(root, "share", "data"), 0755))
				check(t, os.WriteFile(filepath.Join(root, "share", "data", "test file"), bytes.Repeat([]byte("A"), 4500), 0644))
				check(t, os.WriteFile(filepath.Join(root, "share", "empty"), nil, 0644))
			}

			build := func(base, output string) []string {
				args := []string{"build", "--id", identifier, "--version", version, "--location", location,
					"--output", filepath.Join(base, output)}
				if name == "binary" {
					return append(args, "--binary", filepath.Join(base, "root", "hello"))
				}
				return append(args, "--inputdir", filepath.Join(base, "root"))
			}
			ref := filepath.Join(dir, "apple.pkg")
			builds := map[string]*exec.Cmd{
				"apple": exec.Command("/usr/bin/pkgbuild", "--compression", "legacy", "--root", root, "--identifier", identifier,
					"--version", version, "--install-location", location, ref),
			}
			for _, xar := range []string{"libxar", "xardoz"} {
				for _, bom := range []string{"mkbom", "gobom"} {
					key := xar + "-" + bom
					cmd := exec.Command(cli, build(dir, key+".pkg")...)
					cmd.Env = append(os.Environ(), "CRATE_XAR_BACKEND="+xar, "CRATE_BOM_BACKEND="+bom)
					builds[key] = cmd
				}
			}
			if linux {
				args := append([]string{linuxImage, "/work/crate-linux"}, build("/work/"+name, "linux.pkg")...)
				builds["linux"] = podman(work, args...)
			}
			// A subtest group waits for every parallel build before comparison.
			t.Run("build", func(t *testing.T) {
				for key, cmd := range builds {
					t.Run(key, func(t *testing.T) {
						t.Parallel()
						t.Log(run(t, cmd))
					})
				}
			})

			var paths []string
			check(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				paths = append(paths, "."+strings.TrimPrefix(path, root))
				return nil
			}))
			slices.Sort(paths)
			want := inspect(t, ref, root, paths, true)
			for key := range builds {
				if key == "apple" {
					continue
				}
				t.Run(key, func(t *testing.T) {
					t.Parallel()
					got := inspect(t, filepath.Join(dir, key+".pkg"), root, paths, false)
					if !slices.Equal(got.bom, want.bom) {
						t.Errorf("lsbom: got %q, pkgbuild %q", got.bom, want.bom)
					}
					if !slices.Equal(got.metadata, want.metadata) {
						t.Errorf("payload: got %q, pkgbuild %q", got.metadata, want.metadata)
					}
				})
			}
			if name == "binary" {
				testLayers(t, root, want, paths)
			}
		})
	}
}

type packageContents struct {
	members  string
	paths    []string
	bom      []string
	metadata []string
}

func payloadListing(path string, paths []string) error {
	// pkgutil can print "cpio read error" and still exit successfully.
	out, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pkgutil: %w: %s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	slices.Sort(got)
	if !slices.Equal(got, paths) {
		return fmt.Errorf("pkgutil --payload-files: got %q, want %q", got, paths)
	}
	return nil
}

func extractXAR(t *testing.T, path string) string {
	dir := t.TempDir()
	cmd := exec.Command("/usr/bin/xar", "-xf", path)
	cmd.Dir = dir
	run(t, cmd)
	return dir
}

func inspect(t *testing.T, path, root string, paths []string, reference bool) packageContents {
	t.Helper()
	members := extractXAR(t, path)
	expanded := filepath.Join(t.TempDir(), "expanded")
	run(t, exec.Command("/usr/sbin/pkgutil", "--expand", path, expanded))
	for _, member := range []string{"Bom", "PackageInfo", "Payload"} {
		if !bytes.Equal(read(t, filepath.Join(members, member)), read(t, filepath.Join(expanded, member))) {
			t.Fatalf("xar and pkgutil disagree on %s", member)
		}
	}
	result := packageContents{members: members, paths: slices.Clone(paths)}
	var info pkg.PackageInfo
	check(t, xml.Unmarshal(read(t, filepath.Join(members, "PackageInfo")), &info))
	if info.Identifier != identifier || info.Version != version || info.InstallLocation != location || info.FormatVersion != "2" || info.Auth != "root" {
		t.Errorf("unexpected PackageInfo: %+v", info)
	}
	listing := run(t, exec.Command("/usr/bin/lsbom", filepath.Join(members, "Bom")))
	// pkgbuild adds ._ files for host metadata such as com.apple.provenance.
	// Verify them within the Apple package only; Linux has no such attributes.
	sidecars := make(map[string]bool)
	for _, line := range strings.Split(listing, "\n") {
		name, _, _ := strings.Cut(line, "\t")
		if reference && strings.HasPrefix(filepath.Base(name), "._") {
			result.paths = append(result.paths, name)
			sidecars[name] = true
			continue
		}
		result.bom = append(result.bom, line)
	}
	slices.Sort(result.paths)
	slices.Sort(result.bom)
	var bomPaths []string
	for _, line := range result.bom {
		name, _, _ := strings.Cut(line, "\t")
		bomPaths = append(bomPaths, name)
	}
	if !slices.Equal(bomPaths, paths) {
		t.Errorf("BOM paths: got %q, want %q", bomPaths, paths)
	}
	if err := payloadListing(path, result.paths); err != nil {
		t.Error(err)
	}
	payload := filepath.Join(members, "Payload")
	r, err := gzip.NewReader(bytes.NewReader(read(t, payload)))
	check(t, err)
	size, err := io.Copy(io.Discard, r)
	check(t, err)
	check(t, r.Close())
	if info.Payload.NumberOfFiles != len(result.paths) || info.Payload.InstallKBytes != int(size/1024) {
		t.Errorf("PackageInfo %+v for %d entries, %d bytes of uncompressed CPIO", info.Payload, len(result.paths), size)
	}
	// Compare mode, numeric owner/group, size and path without inode or timestamps.
	cmd := exec.Command("/usr/bin/tar", "--numeric-owner", "-tvf", payload)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	for _, line := range strings.Split(run(t, cmd), "\n") {
		f := strings.Fields(line)
		if len(f) < 9 {
			t.Fatalf("unexpected tar listing: %s", line)
		}
		name := strings.Join(f[8:], " ")
		if !sidecars[name] {
			result.metadata = append(result.metadata, strings.Join([]string{f[0], f[2], f[3], f[4], name}, " "))
		}
	}
	slices.Sort(result.metadata)
	files := t.TempDir()
	run(t, exec.Command("/usr/bin/tar", "-xf", payload, "-C", files))
	for _, rel := range paths {
		src := filepath.Join(root, rel)
		entry, err := os.Stat(src)
		check(t, err)
		if entry.Mode().IsRegular() && !bytes.Equal(read(t, src), read(t, filepath.Join(files, rel))) {
			t.Errorf("payload differs from input: %s", rel)
		}
	}
	title := run(t, exec.Command("/usr/sbin/installer", "-pkginfo", "-pkg", path))
	if title == "" || strings.HasPrefix(title, "installer: Error") {
		t.Fatalf("invalid Installer metadata: %s", title)
	}
	choices := run(t, exec.Command("/usr/sbin/installer", "-showChoicesXML", "-pkg", path))
	var plist struct {
		XMLName xml.Name   `xml:"plist"`
		Choices []struct{} `xml:"array>dict"`
	}
	check(t, xml.Unmarshal([]byte(choices), &plist))
	if len(plist.Choices) == 0 {
		t.Fatal("Installer returned no choices")
	}
	return result
}

func testLayers(t *testing.T, root string, ref packageContents, paths []string) {
	members := ref.members
	apple, err := pkg.NewLibxarBackend()
	check(t, err)
	for key, writer := range map[string]pkg.XARBackend{"system": apple, "go": pkg.NewXardozBackend()} {
		t.Run("repack-"+key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "repacked.pkg")
			check(t, writer.Create(members, path))
			dir := extractXAR(t, path)
			for _, member := range []string{"Bom", "PackageInfo", "Payload"} {
				if !bytes.Equal(read(t, filepath.Join(dir, member)), read(t, filepath.Join(members, member))) {
					t.Errorf("repacked %s differs", member)
				}
			}
			check(t, payloadListing(path, ref.paths))
		})
	}
	t.Run("payload-only", func(t *testing.T) {
		dir := t.TempDir()
		for _, member := range []string{"Bom", "PackageInfo"} {
			check(t, os.WriteFile(filepath.Join(dir, member), read(t, filepath.Join(members, member)), 0644))
		}
		// Keep a diagnostic for the old format without assuming future Apple
		// versions will always reject newc. The broken control must fail.
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		check(t, c1p0.CreateArchive(root, gz))
		check(t, gz.Close())
		payload := filepath.Join(dir, "Payload")
		check(t, os.WriteFile(payload, buf.Bytes(), 0644))
		control := filepath.Join(t.TempDir(), "newc.pkg")
		check(t, apple.Create(dir, control))
		t.Logf("newc: %v", payloadListing(control, paths))
		check(t, os.WriteFile(payload, []byte("invalid payload"), 0644))
		broken := filepath.Join(t.TempDir(), "corrupt.pkg")
		check(t, apple.Create(dir, broken))
		if payloadListing(broken, paths) == nil {
			t.Fatal("accepted invalid payload")
		}
		_, _, err := pkg.CreatePayload(root, payload)
		check(t, err)
		candidate := filepath.Join(t.TempDir(), "candidate.pkg")
		check(t, apple.Create(dir, candidate))
		check(t, payloadListing(candidate, paths))
	})
}
