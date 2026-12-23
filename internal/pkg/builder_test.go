package pkg

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/virtualpeter/gobom"
)

func TestBuild(t *testing.T) {
	// Exercise the Linux writers in the ordinary Mac test run too.
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	tmpDir := t.TempDir()
	inputDir := filepath.Join(tmpDir, "input")
	outputPath := filepath.Join(tmpDir, "test.pkg")

	// Create test directory structure
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		t.Fatalf("Failed to create input directory: %v", err)
	}

	// Create test files
	testFiles := map[string]string{
		"bin/myapp":       "#!/bin/bash\necho 'Hello'",
		"share/data.txt":  "Some data",
		"etc/config.conf": "key=value",
	}

	for relPath, content := range testFiles {
		fullPath := filepath.Join(inputDir, relPath)
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create subdirectory: %v", err)
		}
		mode := os.FileMode(0644)
		if relPath == "bin/myapp" {
			mode = 0755 // Executable
		}
		if err := os.WriteFile(fullPath, []byte(content), mode); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
	}

	config := BuildConfig{
		InputDir:        inputDir,
		OutputPath:      outputPath,
		Identifier:      "com.example.test",
		Version:         "1.0.0",
		InstallLocation: "/usr/local",
		NoXattrs:        true,
	}

	// Build package
	err := Build(config)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("xar!")) {
		t.Fatal("expected a XAR header")
	}
	bom := readXARMember(t, data, "Bom")
	pkgInfo := readXARMember(t, data, "PackageInfo")
	if !bytes.HasPrefix(bom, []byte("BOMStore")) || !bytes.Contains(pkgInfo, []byte(`identifier="com.example.test"`)) {
		t.Fatal("expected a compressed BOM and PackageInfo with the requested package identifier")
	}
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", outputPath).CombinedOutput()
		got := strings.Split(strings.TrimSpace(string(out)), "\n")
		slices.Sort(got)
		want := []string{".", "./bin", "./bin/myapp", "./etc", "./etc/config.conf", "./share", "./share/data.txt"}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("pkgutil --payload-files: %v, got %q, want %q", err, got, want)
		}
	}
}

func readXARMember(t *testing.T, archive []byte, name string) []byte {
	t.Helper()
	tocLen := binary.BigEndian.Uint64(archive[8:16])
	zr, err := zlib.NewReader(bytes.NewReader(archive[28 : 28+tocLen]))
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
	heap := archive[28+tocLen:]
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
	t.Fatalf("missing XAR member %s", name)
	return nil
}

// copyDirectory and stageBinaryFile materialise a scanned tree, as the
// mkbom path does.
func copyDirectory(src, dst string, filter bool) error {
	m, err := scanDirectory(src, filter)
	if err != nil {
		return err
	}
	return m.stage(dst)
}

func stageBinaryFile(binary, rel, dst string) error {
	m, err := scanBinary(binary, rel)
	if err != nil {
		return err
	}
	return m.stage(dst)
}

func TestForcedBOMBackend(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(t.TempDir(), "Bom")
	t.Setenv("CRATE_BOM_BACKEND", "unknown")
	if err := GenerateBOM(root, dest); err == nil {
		t.Fatal("unknown BOM backend silently accepted")
	}
	if runtime.GOOS != "darwin" {
		t.Setenv("CRATE_BOM_BACKEND", "mkbom")
		if err := GenerateBOM(root, dest); err == nil {
			t.Fatal("forced macOS backend silently fell back to Go")
		}
	}
}

func TestCopyDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "src")
	dstDir := filepath.Join(tmpDir, "dst")

	// Create source directory with files
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	testFile := filepath.Join(srcDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("test content"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Copy directory
	if err := copyDirectory(srcDir, dstDir, true); err != nil {
		t.Fatalf("copyDirectory failed: %v", err)
	}

	// Verify destination exists
	copiedFile := filepath.Join(dstDir, "test.txt")
	if _, err := os.Stat(copiedFile); os.IsNotExist(err) {
		t.Fatal("File was not copied")
	}

	// Verify content
	content, err := os.ReadFile(copiedFile)
	if err != nil {
		t.Fatalf("Failed to read copied file: %v", err)
	}
	if string(content) != "test content" {
		t.Errorf("Content mismatch: expected 'test content', got '%s'", string(content))
	}
}

func TestStageLinksAndModes(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	stat := func(path string) os.FileInfo {
		t.Helper()
		info, err := os.Lstat(path)
		must(err)
		return info
	}
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "staged")
	locked := filepath.Join(src, "locked")
	must(os.Mkdir(locked, 0700))
	data := filepath.Join(locked, "data")
	must(os.WriteFile(data, []byte("not a program"), 0600))
	must(os.Link(data, filepath.Join(src, "alias")))
	must(os.Chmod(data, 0750|os.ModeSetuid|os.ModeSetgid))
	must(os.Chmod(locked, 0555|os.ModeSticky))
	t.Cleanup(func() { os.Chmod(locked, 0700) })
	t.Cleanup(func() { removeStaging(dst) })
	must(os.Chmod(src, 0775))
	links := map[string]string{"link": "locked/data", "dir": "locked", "dangling": "../missing"}
	for name, target := range links {
		must(os.Symlink(target, filepath.Join(src, name)))
	}
	if runtime.GOOS == "darwin" {
		must(setSymlinkMode(filepath.Join(src, "link"), 0700))
	}
	must(copyDirectory(src, dst, true))
	for _, name := range []string{".", "locked", "locked/data", "alias", "link", "dir", "dangling"} {
		from, to := stat(filepath.Join(src, name)), stat(filepath.Join(dst, name))
		if from.Mode() != to.Mode() || os.SameFile(from, to) {
			t.Errorf("%s: expected independent staged copy with mode %s, got %s", name, from.Mode(), to.Mode())
		}
	}
	if !os.SameFile(stat(filepath.Join(dst, "locked/data")), stat(filepath.Join(dst, "alias"))) {
		t.Error("staged names don't share an inode")
	}
	for name, want := range links {
		got, err := os.Readlink(filepath.Join(dst, name))
		must(err)
		if got != want {
			t.Errorf("%s points to %q, want %q", name, got, want)
		}
	}
	removeStaging(dst)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatalf("read-only staging directory left behind: %v", err)
	}
	must(stageBinaryFile(data, "bin/tool", dst))
	if got, want := stat(filepath.Join(dst, "bin/tool")).Mode(), stat(data).Mode(); got != want {
		t.Errorf("binary mode %s, want %s", got, want)
	}
}

func TestRejectSpecialFiles(t *testing.T) {
	src := t.TempDir()
	fifo := filepath.Join(src, "pipe")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyDirectory(src, filepath.Join(t.TempDir(), "stage"), true); err == nil {
		t.Fatal("staged a FIFO")
	}
	if err := stageBinaryFile(fifo, "tool", t.TempDir()); err == nil {
		t.Fatal("accepted FIFO as a binary")
	}
}

func TestStageFiltersAndTimes(t *testing.T) {
	src := t.TempDir()
	stamp := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, name := range []string{".DS_Store", "CVS/Entries", ".svn/entries", "sub/.DS_Store", "sub/keep", "CVS.txt", ".svn.bak", ".git/HEAD", ".hg/store", "sub/.git", ".hgignore", ".gitignore"} {
		path := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"sub/keep", "sub", "."} {
		if err := os.Chtimes(filepath.Join(src, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	list := func(root string) (names []string) {
		filepath.WalkDir(root, func(path string, _ os.DirEntry, _ error) error {
			rel, _ := filepath.Rel(root, path)
			names = append(names, rel)
			return nil
		})
		return names
	}
	filtered, unfiltered := filepath.Join(t.TempDir(), "f"), filepath.Join(t.TempDir(), "u")
	if err := copyDirectory(src, filtered, true); err != nil {
		t.Fatal(err)
	}
	if err := copyDirectory(src, unfiltered, false); err != nil {
		t.Fatal(err)
	}
	if got, want := list(filtered), []string{".", ".gitignore", ".hgignore", ".svn.bak", "CVS.txt", "sub", "sub/keep"}; !slices.Equal(got, want) {
		t.Errorf("filtered: got %q, want %q", got, want)
	}
	if got, want := list(unfiltered), list(src); !slices.Equal(got, want) {
		t.Errorf("unfiltered: got %q, want %q", got, want)
	}
	for _, name := range []string{"sub/keep", "sub", "."} {
		info, err := os.Stat(filepath.Join(filtered, name))
		if err != nil || !info.ModTime().Equal(stamp) {
			t.Errorf("%s: modification time %v, want %v (%v)", name, info.ModTime(), stamp, err)
		}
	}
}

func TestBuildApp(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	app := writeApp(t, []byte(mixedXML))
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", ".DS_Store"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(app, "Contents", "Helpers", "Helper.app", "Contents")
	if err := os.MkdirAll(helper, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(helper, "Info.plist"), []byte(strings.Replace(mixedXML, "org.example.Sample", "org.example.helper", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("MacOS", filepath.Join(app, "Contents", "link")); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	if err := setSymlinkTime(filepath.Join(app, "Contents", "link"), stamp); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "staged")
	if err := copyDirectory(app, staged, false); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(staged, "Contents", "link")); err != nil {
		t.Fatal(err)
	} else if !info.ModTime().Equal(stamp) {
		t.Errorf("symlink time not preserved: %v", info.ModTime())
	}
	work := t.TempDir()
	out := filepath.Join(work, "app.pkg")
	if err := Build(BuildConfig{App: app, OutputPath: out, Identifier: "org.example.Sample", Version: "2.3.4", InstallLocation: "/Applications", NoXattrs: true}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	got, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := ".\n./TestApp.app\n./TestApp.app/Contents\n./TestApp.app/Contents/Helpers\n" +
		"./TestApp.app/Contents/Helpers/Helper.app\n./TestApp.app/Contents/Helpers/Helper.app/Contents\n" +
		"./TestApp.app/Contents/Helpers/Helper.app/Contents/Info.plist\n./TestApp.app/Contents/Info.plist\n" +
		"./TestApp.app/Contents/MacOS\n./TestApp.app/Contents/MacOS/.DS_Store\n./TestApp.app/Contents/link\n"
	lines := strings.SplitAfter(string(got), "\n")
	slices.Sort(lines)
	if strings.Join(lines, "") != want {
		t.Errorf("app payload:\n%s\nwant:\n%s", got, want)
	}
	expanded := filepath.Join(work, "expanded")
	if err := exec.Command("/usr/sbin/pkgutil", "--expand", out, expanded).Run(); err != nil {
		t.Fatal(err)
	}
	bom, err := gobom.ReadBOM(filepath.Join(expanded, "Bom"))
	if err != nil || bom[0].Path != "." || bom[0].Mode != 0 {
		t.Errorf("BOM root must have mode 0 like pkgbuild --component: %+v, %v", bom[0], err)
	}
	data, err := os.ReadFile(filepath.Join(expanded, "PackageInfo"))
	if err != nil {
		t.Fatal(err)
	}
	var info PackageInfo
	if err := xml.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Bundles) != 1 || info.Bundles[0] != (BundleRef{"./TestApp.app", "org.example.Sample", "2.3.4", "502"}) ||
		info.Payload.NumberOfFiles != 10 {
		t.Errorf("unexpected PackageInfo:\n%s", data)
	}
}

func TestBuildScriptsAndXattrs(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	name := "com.example.note"
	if runtime.GOOS == "linux" {
		name = "user.note"
	}
	if err := setXattrForTest(filepath.Join(root, "hello"), name, []byte("sidecar-value")); err != nil {
		t.Skip(err)
	}
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "preinstall"), []byte("#!/bin/sh\necho pre\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "postinstall"), []byte("#!/bin/sh\necho post\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(scripts, "tools"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "tools", "helper.txt"), []byte("helper\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "test.pkg")
	if err := Build(BuildConfig{
		InputDir: root, ScriptsDir: scripts, OutputPath: out,
		Identifier: "com.example.test", Version: "1.0.0", InstallLocation: "/usr/local",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info := readXARMember(t, data, "PackageInfo")
	if !bytes.Contains(info, []byte(`<preinstall file="./preinstall" timeout="600"`)) ||
		!bytes.Contains(info, []byte(`<postinstall file="./postinstall" timeout="600"`)) {
		t.Fatalf("PackageInfo scripts:\n%s", info)
	}
	scriptsMember := readXARMember(t, data, "Scripts")
	zr, err := gzip.NewReader(bytes.NewReader(scriptsMember))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("./tools/helper.txt")) || !bytes.Contains(raw, []byte("./preinstall")) {
		t.Fatal("Scripts archive missing helper or preinstall")
	}
	if runtime.GOOS == "darwin" {
		listing, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", out).Output()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(listing, []byte("./._hello")) {
			t.Fatalf("payload missing sidecar:\n%s", listing)
		}
	}
	plain := filepath.Join(t.TempDir(), "plain.pkg")
	if err := Build(BuildConfig{
		InputDir: root, OutputPath: plain, NoXattrs: true,
		Identifier: "com.example.test", Version: "1.0.0", InstallLocation: "/usr/local",
	}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		listing, err := exec.Command("/usr/sbin/pkgutil", "--payload-files", plain).Output()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(listing, []byte("./._hello")) {
			t.Fatalf("--no-xattrs still wrote a sidecar:\n%s", listing)
		}
	}
}

func TestBuildStats(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), bytes.Repeat([]byte("x"), 10000), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "a"), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "c"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, compression := range []string{"", "pbzx"} {
		var stats BuildStats
		out := filepath.Join(t.TempDir(), "s.pkg")
		if err := Build(BuildConfig{InputDir: root, OutputPath: out, NoXattrs: true, Identifier: "x.y", Version: "1",
			InstallLocation: "/usr/local", Compression: compression, Stats: &stats}); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		wantComp := map[string]string{"": "gzip", "pbzx": "pbzx"}[compression]
		if stats.Entries != 4 || stats.ContentBytes != 10005 || stats.OutputBytes != fi.Size() ||
			stats.Compression != wantComp || stats.Elapsed <= 0 || stats.PayloadBytes <= 0 || stats.PayloadBytes >= stats.OutputBytes {
			t.Errorf("%q: %+v (package is %d bytes)", compression, stats, fi.Size())
		}
	}
}

func TestBuildAssembled(t *testing.T) {
	t.Setenv("CRATE_XAR_BACKEND", "xardoz")
	t.Setenv("CRATE_BOM_BACKEND", "gobom")
	root := t.TempDir()
	app := writeApp(t, []byte(mixedXML))
	lib := filepath.Join(root, "LibraryRoot")
	if err := os.MkdirAll(filepath.Join(lib, "LaunchDaemons"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "LaunchDaemons", "org.example.plist"), []byte("plist"), 0644); err != nil {
		t.Fatal(err)
	}
	paths := filepath.Join(root, "myapp.paths")
	if err := os.WriteFile(paths, []byte("/opt/myapp/bin\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "assembled.pkg")
	if err := Build(BuildConfig{
		Sources: []Source{
			{Kind: SourceApp, Src: app, Dest: "/Applications"},
			{Kind: SourceInputDir, Src: lib, Dest: "/Library"},
			{Kind: SourceFile, Src: paths, Dest: "/private/etc/paths.d/myapp"},
		},
		OutputPath: out, Identifier: "org.example.Sample", Version: "2.3.4", NoXattrs: true,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info := readXARMember(t, data, "PackageInfo")
	if !bytes.Contains(info, []byte(`install-location="/"`)) || !bytes.Contains(info, []byte(`path="./Applications/TestApp.app"`)) {
		t.Fatalf("PackageInfo:\n%s", info)
	}
	bom, err := gobom.ReadBOM(writeTemp(t, readXARMember(t, data, "Bom")))
	if err != nil {
		t.Fatal(err)
	}
	modes := make(map[string]uint16, len(bom))
	for _, e := range bom {
		modes[e.Path] = e.Mode
	}
	for _, path := range []string{".", "./Applications", "./Library", "./private", "./private/etc", "./private/etc/paths.d"} {
		if mode, ok := modes[path]; !ok || mode != 0o40755 {
			t.Errorf("%s BOM mode = %o, present %v; want 40755", path, mode, ok)
		}
	}
	for _, path := range []string{"./Applications/TestApp.app", "./Library/LaunchDaemons", "./private/etc/paths.d/myapp"} {
		if modes[path] == 0 {
			t.Errorf("%s must keep its source mode", path)
		}
	}
}

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Bom")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}
