package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crate/internal/pkg"
	"github.com/virtualpeter/koly"
)

func TestDMGListExtractBuild(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(image, koly.SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := ListCommand([]string{image}); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "out")
	if err := os.Mkdir(out, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractCommand([]string{image, out}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "Sample.app", "Contents", "Info.plist")); err != nil {
		t.Fatal(err)
	}

	pkgPath := filepath.Join(dir, "sample.pkg")
	if err := BuildCommand([]string{"--app", image, "--output", pkgPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pkgPath); err != nil {
		t.Fatal(err)
	}

	inner := image + ":Sample.app"
	info, err := pkg.ParseInfoPlist(inner)
	if err != nil {
		t.Fatal(err)
	}
	if info.Identifier != "com.example.sample" {
		t.Fatalf("id=%q", info.Identifier)
	}

	pkg2 := filepath.Join(dir, "inner.pkg")
	if err := BuildCommand([]string{"--app", "/Applications==" + inner, "--id", "com.example.sample", "--output", pkg2}); err != nil {
		t.Fatal(err)
	}
}

func TestDMGMultiAppError(t *testing.T) {
	dir := t.TempDir()
	for _, fs := range []string{"hfs", "apfs"} {
		image := filepath.Join(dir, fs+".dmg")
		if err := os.WriteFile(image, koly.SampleMultiImage(fs), 0644); err != nil {
			t.Fatal(err)
		}
		err := BuildCommand([]string{"--app", image, "--output", filepath.Join(dir, fs+".pkg")})
		if err == nil || !strings.Contains(err.Error(), "several apps") {
			t.Fatalf("%s build: %v", fs, err)
		}
		if !strings.Contains(err.Error(), "Sample.app") || !strings.Contains(err.Error(), "Other.app") {
			t.Fatalf("%s build error should list apps: %v", fs, err)
		}
		err = ExtractCommand([]string{image, filepath.Join(dir, fs+"-out")})
		if err == nil || !strings.Contains(err.Error(), "several apps") {
			t.Fatalf("%s extract: %v", fs, err)
		}
		if _, err := pkg.ParseInfoPlist(image); err == nil || !strings.Contains(err.Error(), "several apps") {
			t.Fatalf("%s plist: %v", fs, err)
		}
	}
}

func TestDMGVerify(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(image, koly.SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCommand([]string{image}); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCommand([]string{filepath.Join(dir, "missing.dmg")}); err == nil {
		t.Fatal("missing image verified")
	}
}

func TestDMGVersion(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(image, koly.SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{image, image + ":Sample.app"} {
		ver, err := pkg.AppVersion(src)
		if err != nil {
			t.Fatal(err)
		}
		if ver != "1.2.3" {
			t.Fatalf("%s: version=%q", src, ver)
		}
	}
	if err := VersionCommand([]string{image}); err != nil {
		t.Fatal(err)
	}

	multi := filepath.Join(dir, "multi.dmg")
	if err := os.WriteFile(multi, koly.SampleMultiImage("apfs"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := pkg.AppVersion(multi); err == nil || !strings.Contains(err.Error(), "several apps") {
		t.Fatalf("multi: %v", err)
	}
	if ver, err := pkg.AppVersion(multi + ":Sample.app"); err != nil || ver != "1.2.3" {
		t.Fatalf("inner: %q %v", ver, err)
	}
}

func TestDMGPkgPassthrough(t *testing.T) {
	dir := t.TempDir()
	inner := buildTinyPkg(t, dir, "com.example.vendor", "9.8.7")
	data, err := os.ReadFile(inner)
	if err != nil {
		t.Fatal(err)
	}
	for _, fs := range []string{"hfs", "apfs"} {
		image := filepath.Join(dir, fs+".dmg")
		if err := os.WriteFile(image, koly.SamplePkgImage(fs, "Vendor.pkg", data), 0644); err != nil {
			t.Fatal(err)
		}

		listed := captureStdout(t, func() error { return ListCommand([]string{image}) })
		if !strings.Contains(listed, "/Vendor.pkg  [pkg] com.example.vendor 9.8.7") {
			t.Fatalf("%s ls=%q", fs, listed)
		}

		ver := strings.TrimSpace(captureStdout(t, func() error { return VersionCommand([]string{image}) }))
		if ver != "9.8.7" {
			t.Fatalf("%s version=%q", fs, ver)
		}

		out := filepath.Join(dir, fs+"-extract")
		if err := os.Mkdir(out, 0755); err != nil {
			t.Fatal(err)
		}
		if err := ExtractCommand([]string{image, out}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(out, "Vendor.pkg"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%s extracted bytes differ", fs)
		}

		copied := filepath.Join(dir, fs+"-Vendor.pkg")
		if err := BuildCommand([]string{"--app", image, "--output", copied}); err != nil {
			t.Fatal(err)
		}
		got, err = os.ReadFile(copied)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%s copied bytes differ", fs)
		}

		named := filepath.Join(dir, fs+"-named.pkg")
		if err := BuildCommand([]string{"--app", image + ":Vendor.pkg", "--output", named}); err != nil {
			t.Fatal(err)
		}
		got, err = os.ReadFile(named)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%s named copy differs", fs)
		}
	}
}

func TestDMGPkgDefaultOutputAndFlags(t *testing.T) {
	dir := t.TempDir()
	inner := buildTinyPkg(t, dir, "com.example.vendor", "9.8.7")
	data, err := os.ReadFile(inner)
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "Vendor.dmg")
	if err := os.WriteFile(image, koly.SamplePkgImage("hfs", "Vendor.pkg", data), 0644); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if err := BuildCommand([]string{"--app", image}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "Vendor.pkg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("default output is not the vendor pkg")
	}
	if err := BuildCommand([]string{"--app", image, "--scripts", dir, "--output", filepath.Join(dir, "no.pkg")}); err == nil || !strings.Contains(err.Error(), "--scripts") {
		t.Fatalf("scripts: %v", err)
	}
	if err := BuildCommand([]string{"--app", "/Applications==" + image, "--output", filepath.Join(dir, "dest.pkg")}); err == nil || !strings.Contains(err.Error(), "dest==src") {
		t.Fatalf("dest: %v", err)
	}
}

func TestDMGMultiPkgError(t *testing.T) {
	dir := t.TempDir()
	a := buildTinyPkg(t, dir, "com.example.one", "1.0.0")
	b := buildTinyPkg(t, dir, "com.example.two", "2.0.0")
	one, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	two, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "multi.dmg")
	if err := os.WriteFile(image, koly.SamplePkgsImage("hfs", map[string][]byte{
		"One.pkg": one, "Two.pkg": two,
	}), 0644); err != nil {
		t.Fatal(err)
	}
	err = BuildCommand([]string{"--app", image, "--output", filepath.Join(dir, "out.pkg")})
	if err == nil || !strings.Contains(err.Error(), "several pkgs") {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(err.Error(), "One.pkg") || !strings.Contains(err.Error(), "Two.pkg") {
		t.Fatalf("build error should list pkgs: %v", err)
	}
	if err := ExtractCommand([]string{image, dir}); err == nil || !strings.Contains(err.Error(), "several pkgs") {
		t.Fatalf("extract: %v", err)
	}
	if _, err := pkg.SourceVersion(image); err == nil || !strings.Contains(err.Error(), "several pkgs") {
		t.Fatalf("version: %v", err)
	}
}

func TestDMGPkgMissingMetadata(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "bad.dmg")
	if err := os.WriteFile(image, koly.SamplePkgImage("hfs", "Vendor.pkg", []byte("not-a-pkg")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := VersionCommand([]string{image}); err == nil {
		t.Fatal("bad pkg version succeeded")
	}
	if err := BuildCommand([]string{"--app", image, "--output", filepath.Join(dir, "out.pkg")}); err == nil {
		t.Fatal("bad pkg build succeeded")
	}
}

func buildTinyPkg(t *testing.T, dir, id, version string) string {
	t.Helper()
	app := filepath.Join(dir, id+".app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	plist := []byte(`<?xml version="1.0"?><plist><dict>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
</dict></plist>`)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), plist, 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, id+".pkg")
	if err := pkg.Build(pkg.BuildConfig{
		App: app, Identifier: id, Version: version,
		InstallLocation: "/Applications", OutputPath: out,
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	callErr := fn()
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	if callErr != nil {
		t.Fatal(callErr)
	}
	return string(out)
}

func TestDMGJSONSource(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(image, koly.SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "crate.json")
	body := `{
  "com.example.sample": {
    "app": { "src": "Sample.dmg:Sample.app", "dest": "/Applications" },
    "version": "1.2.3"
  }
}`
	if err := os.WriteFile(cfg, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "json.pkg")
	if err := BuildCommand([]string{"--config", cfg, "--output", out}); err != nil {
		t.Fatal(err)
	}
}
