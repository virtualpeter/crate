//go:build compat

package main_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"crate/internal/pkg"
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

type fixture struct {
	name, location string
	// component compares --app with pkgbuild --component. Otherwise the
	// reference is pkgbuild --root.
	component, app bool
}

var fixtures = []fixture{
	{name: "binary", location: location},
	// XML-sensitive characters must survive PackageInfo serialization.
	{name: "nested", location: "/Library/Acme & Tools"},
	{name: "links", location: location},
	{name: "app", location: "/Applications", component: true, app: true},
	{name: "app-root", location: "/Applications", app: true},
}

const appPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key>
			<string>Text</string>
			<key>LSItemContentTypes</key>
			<array><string>public.plain-text</string></array>
		</dict>
	</array>
	<key>LSUIElement</key>
	<true/>
	<key>CFBundleExecutable</key>
	<string>Sample</string>
	<key>CFBundleIdentifier</key>
	<string>org.example.Sample</string>
	<key>CFBundleShortVersionString</key>
	<string>2.3</string>
	<key>CFBundleVersion</key>
	<string>502</string>
</dict>
</plist>
`

// excluded mirrors pkgbuild --root's default filters.
func excluded(entry os.DirEntry) bool {
	if entry.IsDir() {
		return entry.Name() == ".svn" || entry.Name() == "CVS"
	}
	return entry.Name() == ".DS_Store"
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
	for _, fx := range fixtures {
		name := fx.name
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(work, name)
			root := filepath.Join(dir, "root")
			check(t, os.MkdirAll(root, 0755))
			if fx.app {
				contents := filepath.Join(root, "Sample.app", "Contents")
				check(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0755))
				check(t, os.WriteFile(filepath.Join(contents, "MacOS", "Sample"), []byte("#!/bin/sh\necho hello\n"), 0755))
				check(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(appPlist), 0644))
				for helper, id := range map[string]string{"Helpers/Helper.app": "org.example.Sample.helper", "PlugIns/Plugin.bundle": "org.example.Sample.plugin"} {
					dir := filepath.Join(contents, helper, "Contents")
					check(t, os.MkdirAll(dir, 0755))
					check(t, os.WriteFile(filepath.Join(dir, "Info.plist"), []byte(strings.Replace(appPlist, "org.example.Sample", id, 1)), 0644))
				}
				check(t, os.Symlink("MacOS/Sample", filepath.Join(contents, "alias")))
				run(t, exec.Command("/bin/chmod", "-h", "777", filepath.Join(contents, "alias")))
			} else {
				check(t, os.WriteFile(filepath.Join(root, "hello"), []byte("#!/bin/sh\necho hello\n"), 0755))
			}
			if name == "nested" {
				check(t, os.MkdirAll(filepath.Join(root, "share", "data"), 0755))
				check(t, os.WriteFile(filepath.Join(root, "share", "data", "test file"), bytes.Repeat([]byte("A"), 4500), 0644))
				check(t, os.WriteFile(filepath.Join(root, "share", "empty"), nil, 0644))
				// pkgbuild --root leaves these out by default.
				check(t, os.MkdirAll(filepath.Join(root, "share", "CVS"), 0755))
				check(t, os.WriteFile(filepath.Join(root, "share", "CVS", "Entries"), []byte("/x/"), 0644))
				check(t, os.MkdirAll(filepath.Join(root, ".svn"), 0755))
				check(t, os.WriteFile(filepath.Join(root, ".svn", "entries"), []byte("12"), 0644))
				check(t, os.WriteFile(filepath.Join(root, "share", ".DS_Store"), []byte("Bud1"), 0644))
			}
			if name == "links" {
				makeLinksFixture(t, root)
			}

			build := func(base, output string) []string {
				args := []string{"build", "--location", fx.location, "--output", filepath.Join(base, output)}
				switch {
				case fx.component:
					// Derive the identifier and version from Info.plist.
					return append(args, "--app", filepath.Join(base, "root", "Sample.app"))
				case name == "binary":
					args = append(args, "--binary", filepath.Join(base, "root", "hello"))
				default:
					args = append(args, "--inputdir", filepath.Join(base, "root"))
				}
				return append(args, "--id", identifier, "--version", version)
			}
			ref := filepath.Join(dir, "apple.pkg")
			apple := exec.Command("/usr/bin/pkgbuild", "--compression", "legacy", "--root", root, "--identifier", identifier,
				"--version", version, "--install-location", fx.location, ref)
			if fx.component {
				apple = exec.Command("/usr/bin/pkgbuild", "--compression", "legacy", "--component",
					filepath.Join(root, "Sample.app"), "--install-location", fx.location, ref)
			}
			builds := map[string]*exec.Cmd{"apple": apple}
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
			dirs := 0
			check(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !fx.component && path != root && excluded(entry) {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
					dirs++
				}
				paths = append(paths, "."+strings.TrimPrefix(path, root))
				return nil
			}))
			slices.Sort(paths)
			reference := inspect(t, ref, root, paths, true, fx, true)
			for key := range builds {
				if key == "apple" {
					continue
				}
				t.Run(key, func(t *testing.T) {
					t.Parallel()
					want := withoutSidecars(reference, fx)
					got := inspect(t, filepath.Join(dir, key+".pkg"), root, paths, false, fx, false)
					if !slices.Equal(got.bom, want.bom) {
						t.Errorf("lsbom: got %q, pkgbuild %q", got.bom, want.bom)
					}
					if !slices.Equal(got.metadata, want.metadata) {
						t.Errorf("payload: got %q, pkgbuild %q", got.metadata, want.metadata)
					}
					gotInfo, wantInfo := got.info, want.info
					// pkgbuild counts AppleDouble sidecar bytes; Crate omits
					// host-only attributes such as provenance, and Linux
					// cannot store those attributes at all. Directory and
					// symlink sizes can also differ across file systems.
					if diff := gotInfo.Payload.InstallKBytes - wantInfo.Payload.InstallKBytes; diff < -4*int64(dirs)-int64(len(reference.paths)) || diff > 4*int64(dirs)+int64(len(reference.paths)) {
						t.Errorf("installKBytes: got %d, pkgbuild %d", gotInfo.Payload.InstallKBytes, wantInfo.Payload.InstallKBytes)
					}
					gotInfo.Payload.InstallKBytes = wantInfo.Payload.InstallKBytes
					if !reflect.DeepEqual(gotInfo, wantInfo) {
						t.Errorf("PackageInfo:\ngot      %+v\npkgbuild %+v", gotInfo, wantInfo)
					}
				})
			}
			if name == "binary" {
				testLayers(t, root, reference, paths)
			}
		})
	}
}

// withoutSidecars is the pkgbuild reference as a Linux build sees it: Linux
// cannot read the host metadata behind pkgbuild's ._ entries.
func withoutSidecars(c packageContents, fx fixture) packageContents {
	sidecar := func(s string) bool {
		name, _, _ := strings.Cut(s, "\t")
		name, _, _ = strings.Cut(name, " ")
		return strings.HasPrefix(path.Base(name), "._")
	}
	removed := len(c.paths)
	c.paths = slices.DeleteFunc(slices.Clone(c.paths), sidecar)
	removed -= len(c.paths)
	c.bom = slices.DeleteFunc(slices.Clone(c.bom), sidecar)
	c.metadata = slices.DeleteFunc(slices.Clone(c.metadata), sidecar)
	if !fx.component {
		c.info.Payload.NumberOfFiles -= removed
	}
	return c
}

// normalize sorts bundle lists, whose order pkgbuild doesn't fix.
func normalize(info pkg.PackageInfo) pkg.PackageInfo {
	info.XMLName = xml.Name{}
	slices.SortFunc(info.Bundles, func(a, b pkg.BundleRef) int { return strings.Compare(a.Path, b.Path) })
	for _, list := range []*pkg.BundleList{&info.BundleVersion, &info.UpgradeBundle, &info.UpdateBundle,
		&info.AtomicUpdateBundle, &info.StrictIdentifier, &info.Relocate} {
		slices.SortFunc(list.Bundles, func(a, b pkg.BundleID) int { return strings.Compare(a.ID, b.ID) })
	}
	return info
}

func makeLinksFixture(t *testing.T, root string) {
	t.Helper()
	path := func(name string) string { return filepath.Join(root, name) }
	check(t, os.Mkdir(path("sub"), 0755))
	check(t, os.Chmod(path("sub"), os.ModeSticky|0755))
	check(t, os.WriteFile(path("data"), []byte("hard-linked data"), 0640))
	check(t, os.Link(path("data"), path("sub/alias")))
	check(t, os.WriteFile(path("separate"), []byte("hard-linked data"), 0640))
	// Inspect these bits in the archive. Never install or execute the fixture.
	check(t, os.WriteFile(path("special"), []byte("not a program"), 0600))
	const special = os.ModeSetuid | os.ModeSetgid | 0750
	check(t, os.Chmod(path("special"), special))
	info, err := os.Lstat(path("special"))
	check(t, err)
	if info.Mode() != special {
		t.Logf("filesystem masked setuid/setgid: checking available source mode %v", info.Mode())
	}
	for name, target := range map[string]string{"relative": "sub/alias", "dir": "sub", "sub/dangling": "../missing"} {
		check(t, os.Symlink(target, path(name)))
		// A shared fixture must use Linux's fixed symlink mode on both hosts.
		run(t, exec.Command("/bin/chmod", "-h", "777", path(name)))
	}
}

type packageContents struct {
	members  string
	paths    []string
	bom      []string
	metadata []string
	info     pkg.PackageInfo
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

// compressibleBytes is deterministic, structured data that xz shrinks well.
func compressibleBytes(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := make([][]byte, 500)
	for i := range words {
		words[i] = make([]byte, 3+r.Intn(12))
		r.Read(words[i])
	}
	b := make([]byte, 0, n+64)
	for len(b) < n {
		b = append(b, words[int(r.ExpFloat64()*60)%len(words)]...)
		if r.Intn(8) == 0 {
			b = append(b, byte(r.Intn(256)))
		}
	}
	return b[:n]
}

type pbzxChunk struct{ size, stored uint64 }

// pbzxChunks reads the chunk table of a pbzx payload.
func pbzxChunks(t *testing.T, payload []byte) (chunkSize uint64, chunks []pbzxChunk) {
	t.Helper()
	if len(payload) < 12 || string(payload[:4]) != "pbzx" {
		t.Fatalf("payload is not pbzx: %q", payload[:min(len(payload), 8)])
	}
	chunkSize = binary.BigEndian.Uint64(payload[4:])
	for rest := payload[12:]; len(rest) > 0; {
		c := pbzxChunk{binary.BigEndian.Uint64(rest), binary.BigEndian.Uint64(rest[8:])}
		chunks = append(chunks, c)
		rest = rest[16+c.stored:]
	}
	return
}

func withoutSidecarLines(lines []string) []string {
	return slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
		name, _, _ := strings.Cut(l, "\t")
		return strings.HasPrefix(path.Base(name), "._")
	})
}

// TestPbzxCompatibility compares Crate's pbzx packages with pkgbuild
// --compression latest on a payload that spans two chunks and holds both
// compressible and incompressible data. CRATE_TEST_LINUX=1 adds a
// CGO_ENABLED=0 Linux build.
func TestPbzxCompatibility(t *testing.T) {
	work := t.TempDir()
	linux := os.Getenv("CRATE_TEST_LINUX") == "1"
	if linux {
		src, err := os.Getwd()
		check(t, err)
		work, err = os.MkdirTemp(src, ".crate-pbzx-")
		check(t, err)
		t.Cleanup(func() { os.RemoveAll(work) })
		t.Log(run(t, podman(work, "-v", src+":/src:ro", "-w", "/src", "-e", "CGO_ENABLED=0",
			linuxImage, "sh", "-ec", "go build -o /work/crate-linux .")))
	}
	cli := filepath.Join(work, "crate")
	run(t, exec.Command("go", "build", "-o", cli, "."))

	root := filepath.Join(work, "root")
	check(t, os.MkdirAll(filepath.Join(root, "share", "data"), 0755))
	check(t, os.WriteFile(filepath.Join(root, "hello"), []byte("#!/bin/sh\necho hello\n"), 0755))
	check(t, os.WriteFile(filepath.Join(root, "share", "data", "big.bin"), compressibleBytes(20<<20, 1), 0644))
	random := make([]byte, 1<<20)
	rand.New(rand.NewSource(2)).Read(random)
	check(t, os.WriteFile(filepath.Join(root, "share", "random.bin"), random, 0644))
	check(t, os.WriteFile(filepath.Join(root, "share", "empty"), nil, 0644))
	check(t, os.Symlink("hello", filepath.Join(root, "alias")))

	const minOS = "26.0"
	ref := filepath.Join(work, "apple.pkg")
	run(t, exec.Command("/usr/bin/pkgbuild", "--compression", "latest", "--min-os-version", minOS, "--root", root,
		"--identifier", identifier, "--version", version, "--install-location", location, ref))
	args := func(base, output string) []string {
		return []string{"build", "--inputdir", filepath.Join(base, "root"), "--output", filepath.Join(base, output),
			"--id", identifier, "--version", version, "--location", location, "--compression", "latest", "--min-os-version", minOS}
	}
	builds := map[string]*exec.Cmd{"crate": exec.Command(cli, args(work, "crate.pkg")...)}
	if linux {
		builds["linux"] = podman(work, append([]string{linuxImage, "/work/crate-linux"}, args("/work", "linux.pkg")...)...)
	}
	for key, cmd := range builds {
		t.Log(key, run(t, cmd))
	}

	var paths []string
	check(t, filepath.WalkDir(root, func(p string, entry os.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, "."+strings.TrimPrefix(p, root))
		}
		return err
	}))
	slices.Sort(paths)

	describe := func(pkgPath string) (bom []string, info pkg.PackageInfo, chunks []pbzxChunk, expanded string) {
		members := extractXAR(t, pkgPath)
		var chunkSize uint64
		chunkSize, chunks = pbzxChunks(t, read(t, filepath.Join(members, "Payload")))
		if chunkSize != 16<<20 {
			t.Errorf("%s: chunk size %d", pkgPath, chunkSize)
		}
		bom = withoutSidecarLines(strings.Split(run(t, exec.Command("/usr/bin/lsbom", filepath.Join(members, "Bom"))), "\n"))
		slices.Sort(bom)
		check(t, xml.Unmarshal(read(t, filepath.Join(members, "PackageInfo")), &info))
		info = normalize(info)
		out := run(t, exec.Command("/usr/sbin/pkgutil", "--payload-files", pkgPath))
		got := withoutSidecarLines(strings.Split(out, "\n"))
		slices.Sort(got)
		if !slices.Equal(got, paths) {
			t.Errorf("%s: pkgutil --payload-files: got %q, want %q", pkgPath, got, paths)
		}
		expanded = filepath.Join(t.TempDir(), "full")
		run(t, exec.Command("/usr/sbin/pkgutil", "--expand-full", pkgPath, expanded))
		checkExtraction(t, filepath.Join(expanded, "Payload"), root, paths)
		checkInstaller(t, pkgPath)
		return
	}
	wantBOM, wantInfo, wantChunks, wantTree := describe(ref)
	if wantInfo.MinimumSystem != minOS {
		t.Fatalf("pkgbuild recorded minimumSystemVersion %q", wantInfo.MinimumSystem)
	}
	wantInfo.Payload = pkg.PayloadInfo{}
	for key := range builds {
		t.Run(key, func(t *testing.T) {
			pkgPath := filepath.Join(work, key+".pkg")
			bom, info, chunks, tree := describe(pkgPath)
			if !slices.Equal(bom, wantBOM) {
				t.Errorf("lsbom: got %q, pkgbuild %q", bom, wantBOM)
			}
			info.Payload = pkg.PayloadInfo{}
			if !reflect.DeepEqual(info, wantInfo) {
				t.Errorf("PackageInfo:\ngot      %+v\npkgbuild %+v", info, wantInfo)
			}
			if len(chunks) != len(wantChunks) {
				t.Errorf("%d chunks, pkgbuild has %d", len(chunks), len(wantChunks))
			}
			var crateTotal, appleTotal uint64
			for _, c := range chunks {
				crateTotal += c.stored
			}
			for _, c := range wantChunks {
				appleTotal += c.stored
			}
			t.Logf("payload: Crate %d bytes in %d chunks, pkgbuild %d", crateTotal, len(chunks), appleTotal)
			// Uncompressed chunk sizes can differ because pkgbuild stores
			// host-only AppleDouble sidecars that Crate omits.
			if crateTotal > appleTotal+appleTotal/20 {
				t.Errorf("payload is more than 5%% larger than pkgbuild's")
			}
			run(t, exec.Command("/usr/bin/diff", "-r", "-x", "._*", filepath.Join(wantTree, "Payload"), filepath.Join(tree, "Payload")))
		})
	}
}

// TestRulesCompatibility compares Crate's bundle rule flags with the same
// settings in a pkgbuild --component-plist, and checks that Installer reads
// the PackageInfo attributes pkgbuild has no option for.
func TestRulesCompatibility(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	work := t.TempDir()
	root := filepath.Join(work, "root")
	contents := filepath.Join(root, "Sample.app", "Contents")
	check(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0755))
	check(t, os.WriteFile(filepath.Join(contents, "MacOS", "Sample"), []byte("#!/bin/sh\n"), 0755))
	check(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(appPlist), 0644))
	cli := filepath.Join(work, "crate")
	run(t, exec.Command("go", "build", "-o", cli, "."))

	componentPlist := filepath.Join(work, "component.plist")
	run(t, exec.Command("/usr/bin/pkgbuild", "--analyze", "--root", root, componentPlist))
	run(t, exec.Command("/usr/libexec/PlistBuddy",
		"-c", "Add :0:BundleIsRelocatable bool true",
		"-c", "Set :0:BundleIsVersionChecked false",
		"-c", "Set :0:BundleOverwriteAction update",
		"-c", "Set :0:BundleHasStrictIdentifier false", componentPlist))
	apple := filepath.Join(work, "apple.pkg")
	run(t, exec.Command("/usr/bin/pkgbuild", "--compression", "legacy", "--root", root, "--component-plist", componentPlist,
		"--identifier", identifier, "--version", version, "--install-location", "/Applications", apple))
	cratePkg := filepath.Join(work, "crate.pkg")
	run(t, exec.Command(cli, "build", "--inputdir", root, "--output", cratePkg, "--id", identifier, "--version", version,
		"--location", "/Applications", "--relocatable", "--version-checked=false", "--bundle-overwrite", "update",
		"--strict-identifier=false"))
	packageInfo := func(path string) pkg.PackageInfo {
		var info pkg.PackageInfo
		check(t, xml.Unmarshal(read(t, filepath.Join(extractXAR(t, path), "PackageInfo")), &info))
		info = normalize(info)
		info.Payload = pkg.PayloadInfo{}
		return info
	}
	if got, want := packageInfo(cratePkg), packageInfo(apple); !reflect.DeepEqual(got, want) {
		t.Errorf("PackageInfo:\ngot      %+v\npkgbuild %+v", got, want)
	}

	restart := filepath.Join(work, "restart.pkg")
	run(t, exec.Command(cli, "build", "--inputdir", root, "--output", restart, "--id", identifier,
		"--postinstall-action", "restart", "--auth", "none"))
	checkInstaller(t, restart)
	if got := run(t, exec.Command("/usr/sbin/installer", "-query", "RestartAction", "-pkg", restart)); got != "RequireRestart" {
		t.Errorf("RestartAction %q", got)
	}
	verbose := run(t, exec.Command("/usr/sbin/installer", "-pkginfo", "-verbose", "-pkg", restart))
	if !strings.Contains(verbose, "Will Restart      : YES") || !strings.Contains(verbose, "Must Authenticate : NO") {
		t.Errorf("installer -pkginfo -verbose:\n%s", verbose)
	}
}

// TestLargeFileCompatibility stages several GiB, so keep it out of normal runs.
// A second entry lets pkgutil detect a truncated size in the ODC header.
func TestScriptsCompatibility(t *testing.T) {
	root := t.TempDir()
	check(t, os.WriteFile(filepath.Join(root, "hello"), []byte("hello\n"), 0644))
	scripts := t.TempDir()
	check(t, os.WriteFile(filepath.Join(scripts, "preinstall"), []byte("#!/bin/sh\necho pre\n"), 0644))
	check(t, os.WriteFile(filepath.Join(scripts, "postinstall"), []byte("#!/bin/sh\necho post\n"), 0644))
	check(t, os.Mkdir(filepath.Join(scripts, "tools"), 0755))
	check(t, os.WriteFile(filepath.Join(scripts, "tools", "helper.txt"), []byte("helper\n"), 0644))
	apple := filepath.Join(t.TempDir(), "apple.pkg")
	run(t, exec.Command("/usr/bin/pkgbuild", "--compression", "legacy", "--root", root, "--scripts", scripts,
		"--identifier", identifier, "--version", version, "--install-location", location, apple))
	cratePkg := filepath.Join(t.TempDir(), "crate.pkg")
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	check(t, pkg.Build(pkg.BuildConfig{
		InputDir: root, ScriptsDir: scripts, OutputPath: cratePkg,
		Identifier: identifier, Version: version, InstallLocation: location,
	}))
	for _, path := range []string{apple, cratePkg} {
		expanded := filepath.Join(t.TempDir(), "expanded")
		run(t, exec.Command("/usr/sbin/pkgutil", "--expand", path, expanded))
		info := read(t, filepath.Join(expanded, "PackageInfo"))
		if !bytes.Contains(info, []byte(`preinstall file="./preinstall"`)) || !bytes.Contains(info, []byte(`postinstall file="./postinstall"`)) {
			t.Errorf("%s: PackageInfo scripts:\n%s", path, info)
		}
		helper := filepath.Join(expanded, "Scripts", "tools", "helper.txt")
		if got := string(read(t, helper)); got != "helper\n" {
			t.Errorf("%s: helper %q", path, got)
		}
	}
}

func TestLargeFileCompatibility(t *testing.T) {
	if os.Getenv("CRATE_TEST_LARGE") != "1" {
		t.Skip("set CRATE_TEST_LARGE=1 to build a package with a file over 4 GiB")
	}
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	root := t.TempDir()
	large := filepath.Join(root, "large")
	check(t, os.WriteFile(large, nil, 0644))
	check(t, os.Truncate(large, 1<<32+123))
	check(t, os.WriteFile(filepath.Join(root, "next"), []byte("after"), 0644))
	path := filepath.Join(t.TempDir(), "large.pkg")
	check(t, pkg.Build(pkg.BuildConfig{
		InputDir: root, OutputPath: path, Identifier: identifier, Version: version, InstallLocation: location, NoXattrs: true,
	}))

	expanded := filepath.Join(t.TempDir(), "expanded")
	run(t, exec.Command("/usr/sbin/pkgutil", "--expand", path, expanded))
	listing := run(t, exec.Command("/usr/bin/lsbom", filepath.Join(expanded, "Bom")))
	if !strings.Contains(listing, "./large\t100644\t0/0\t4294967419\t3887939876\n") {
		t.Fatalf("unexpected large-file metadata: %s", listing)
	}
	check(t, payloadListing(path, []string{".", "./large", "./next"}))
	checkInstaller(t, path)

	t.Run("stored-XAR-member", func(t *testing.T) {
		// The sparse source compresses to only a few MiB. Keep the same CPIO,
		// BOM and PackageInfo, but force the gzip stream itself over 4 GiB.
		payload := filepath.Join(expanded, "Payload")
		in, err := os.Open(payload)
		check(t, err)
		defer in.Close()
		r, err := gzip.NewReader(in)
		check(t, err)
		stored := filepath.Join(expanded, "stored.gz")
		out, err := os.Create(stored)
		check(t, err)
		gz, err := gzip.NewWriterLevel(out, gzip.NoCompression)
		check(t, err)
		gz.Header.OS = 3
		_, err = io.Copy(gz, r)
		check(t, errors.Join(err, r.Close(), gz.Close(), out.Close()))
		check(t, os.Rename(stored, payload))
		info, err := os.Stat(payload)
		check(t, err)
		if info.Size() <= 1<<32 {
			t.Fatalf("Payload is only %d bytes", info.Size())
		}
		t.Logf("stored Payload: %d bytes", info.Size())
		largePkg := filepath.Join(t.TempDir(), "large-member.pkg")
		check(t, pkg.NewXardozBackend().Create(expanded, largePkg))
		extracted := extractXAR(t, largePkg)
		run(t, exec.Command("/usr/bin/cmp", payload, filepath.Join(extracted, "Payload")))
		check(t, payloadListing(largePkg, []string{".", "./large", "./next"}))
		checkInstaller(t, largePkg)
	})
}

func inspect(t *testing.T, path, root string, paths []string, reference bool, fx fixture, keepSidecars bool) packageContents {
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
	wantID, wantVersion := identifier, version
	if fx.component {
		wantID, wantVersion = "org.example.Sample", "2.3.0"
	}
	if info.Identifier != wantID || info.Version != wantVersion || info.InstallLocation != fx.location {
		t.Errorf("unexpected PackageInfo: %+v", info)
	}
	// --component records only the named bundle; --root also records the
	// helper and plug-in inside it.
	if wantBundles := map[bool]int{true: 1, false: 3}[fx.component]; fx.app && len(info.Bundles) != wantBundles {
		t.Errorf("expected %d bundles: %+v", wantBundles, info.Bundles)
	}
	listing := run(t, exec.Command("/usr/bin/lsbom", filepath.Join(members, "Bom")))
	// pkgbuild adds ._ files for host metadata such as com.apple.provenance.
	// Crate omits those host-only attributes, and Linux cannot store them.
	sidecars := make(map[string]bool)
	for _, line := range strings.Split(listing, "\n") {
		name, _, _ := strings.Cut(line, "\t")
		if strings.HasPrefix(filepath.Base(name), "._") {
			if !keepSidecars {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 5 || fields[2] != "0/0" || fields[3] != "0" || fields[4] != "0" {
				t.Errorf("unexpected sidecar BOM record: %s", line)
			}
			slash := strings.LastIndexByte(name, '/')
			owner := name[:slash+1] + strings.TrimPrefix(name[slash+1:], "._")
			if entry, err := os.Lstat(filepath.Join(root, owner)); err == nil {
				want := fmt.Sprintf("%o", entry.Sys().(*syscall.Stat_t).Mode)
				if fields[1] != want {
					t.Errorf("sidecar BOM mode %s, want owner mode %s", fields[1], want)
				}
			}
			result.paths = append(result.paths, name)
			result.bom = append(result.bom, line)
			sidecars[name] = true
			continue
		}
		entry, err := os.Lstat(filepath.Join(root, name))
		check(t, err)
		fields := strings.Split(line, "\t")
		mode := fmt.Sprintf("%o", entry.Sys().(*syscall.Stat_t).Mode)
		if fx.component && name == "." {
			mode = "0" // the synthetic root leaves the install location alone
		}
		if len(fields) < 3 || fields[1] != mode || fields[2] != "0/0" {
			t.Errorf("unexpected BOM mode or ownership: %s (source %v)", line, entry.Mode())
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
	wantPaths := paths
	if keepSidecars {
		wantPaths = result.paths
	}
	if !slices.Equal(bomPaths, wantPaths) {
		t.Errorf("BOM paths: got %q, want %q", bomPaths, wantPaths)
	}
	if err := payloadListing(path, result.paths); err != nil {
		t.Error(err)
	}
	wantFiles := len(paths)
	// pkgbuild --root counts AppleDouble entries; --component does not.
	if keepSidecars && !fx.component {
		wantFiles += len(sidecars)
	}
	if fx.component {
		wantFiles--
	}
	if info.Payload.NumberOfFiles != wantFiles {
		t.Errorf("PackageInfo lists %d entries, want %d", info.Payload.NumberOfFiles, wantFiles)
	}
	result.info = normalize(info)
	payload := filepath.Join(members, "Payload")
	r, err := gzip.NewReader(bytes.NewReader(read(t, payload)))
	check(t, err)
	raw, err := io.ReadAll(r)
	check(t, err)
	check(t, r.Close())
	result.metadata = inspectODC(t, raw, root, paths, sidecars, reference)
	listed := strings.Split(run(t, exec.Command("/usr/bin/tar", "-tf", payload)), "\n")
	slices.Sort(listed)
	if !slices.Equal(listed, result.paths) {
		t.Errorf("tar paths: got %q, want %q", listed, result.paths)
	}
	// AppleDouble entries can share a hard-linked file's inode. Generic tar
	// may pair them with the file instead of its alias, even with --exclude.
	full := filepath.Join(t.TempDir(), "full")
	run(t, exec.Command("/usr/sbin/pkgutil", "--expand-full", path, full))
	checkExtraction(t, filepath.Join(full, "Payload"), root, paths)
	if !reference && len(sidecars) == 0 {
		files := t.TempDir()
		run(t, exec.Command("/usr/bin/tar", "-xf", payload, "--no-same-owner", "--no-same-permissions", "-C", files))
		checkExtraction(t, files, root, paths)
	}
	checkInstaller(t, path)
	return result
}

// Read the numeric fields directly: tar -tv annotates hard links differently
// depending on traversal order, and may display a zero size for an alias.
// pkgbuild takes directory link counts from the source, including filtered
// children. Crate counts the archived children, so compare directories
// against their own rule.
func inspectODC(t *testing.T, raw []byte, root string, paths []string, sidecars map[string]bool, reference bool) []string {
	t.Helper()
	children := make(map[string]int)
	for _, p := range paths {
		if p != "." {
			parent, _ := path.Split(p)
			children[strings.TrimSuffix(parent, "/")]++
		}
	}
	octal := func(b []byte) int {
		n, err := strconv.ParseUint(string(b), 8, 64)
		check(t, err)
		return int(n)
	}
	var metadata []string
	for {
		if len(raw) < 76 || string(raw[:6]) != "070707" {
			t.Fatal("missing odc record or trailer")
		}
		h := raw[:76]
		end := 76 + octal(h[59:65])
		size := octal(h[65:76])
		if end <= 76 || end+size > len(raw) || raw[end-1] != 0 {
			t.Fatalf("invalid odc name or data size: %q", h)
		}
		name := string(raw[76 : end-1])
		raw = raw[end+size:]
		if name == "TRAILER!!!" {
			break
		}
		if sidecars[name] {
			mode, links := octal(h[18:24]), octal(h[36:42])
			if mode&0o170000 != 0o100000 || octal(h[24:36]) != 0 || size == 0 {
				t.Errorf("%s: sidecar mode=%o uid/gid=%s links=%d size=%d", name, mode, h[24:36], links, size)
			}
			metadata = append(metadata, fmt.Sprintf("%s %o %d %d", name, mode, links, size))
			continue
		}
		entry, err := os.Lstat(filepath.Join(root, name))
		check(t, err)
		stat := entry.Sys().(*syscall.Stat_t)
		mode, links := octal(h[18:24]), octal(h[36:42])
		wantLinks := int(stat.Nlink)
		if entry.IsDir() && !reference {
			wantLinks = 2 + children[name]
		}
		if mode != int(stat.Mode) || octal(h[24:36]) != 0 || links != wantLinks {
			t.Errorf("%s: mode=%o uid/gid=%s links=%d, want %o 0/0 %d", name, mode, h[24:36], links, stat.Mode, wantLinks)
		}
		record := fmt.Sprintf("%s %o %d %d", name, mode, links, size)
		if entry.IsDir() {
			record = fmt.Sprintf("%s %o dir", name, mode)
		}
		metadata = append(metadata, record)
	}
	slices.Sort(metadata)
	return metadata
}

func checkExtraction(t *testing.T, files, root string, paths []string) {
	t.Helper()
	type pair struct{ src, dst os.FileInfo }
	var regular []pair
	for _, rel := range paths {
		src, dst := filepath.Join(root, rel), filepath.Join(files, rel)
		want, err := os.Lstat(src)
		check(t, err)
		got, err := os.Lstat(dst)
		check(t, err)
		if got.Mode().Type() != want.Mode().Type() {
			t.Fatalf("%s: extracted %v, want %v", rel, got.Mode(), want.Mode())
		}
		if want.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(src)
			check(t, err)
			actual, err := os.Readlink(dst)
			check(t, err)
			if actual != target {
				t.Errorf("%s points to %q, want %q", rel, actual, target)
			}
			continue
		}
		if rel != "." && got.Mode().Perm() != want.Mode().Perm() {
			t.Errorf("%s: extracted permissions %o, want %o", rel, got.Mode().Perm(), want.Mode().Perm())
		}
		if want.Mode().IsRegular() {
			if !bytes.Equal(read(t, src), read(t, dst)) {
				t.Errorf("payload differs from input: %s", rel)
			}
			for _, p := range regular {
				if os.SameFile(p.src, want) != os.SameFile(p.dst, got) {
					t.Errorf("%s and %s: hard-link relationship changed", p.src.Name(), rel)
				}
			}
			regular = append(regular, pair{want, got})
		}
	}
}

func checkInstaller(t *testing.T, path string) {
	t.Helper()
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
		cmd := exec.Command("/usr/bin/cpio", "-o", "--format=newc", "-0", "-R", "0:0")
		cmd.Dir = root
		cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
		newc, err := cmd.Output()
		check(t, err)
		if !bytes.HasPrefix(newc, []byte("070701")) {
			t.Fatal("expected a native newc archive")
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		gz.Header.OS = 3
		_, err = gz.Write(newc)
		check(t, err)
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
		_, err = pkg.CreatePayload(root, payload)
		check(t, err)
		candidate := filepath.Join(t.TempDir(), "candidate.pkg")
		check(t, apple.Create(dir, candidate))
		check(t, payloadListing(candidate, paths))
	})
}
