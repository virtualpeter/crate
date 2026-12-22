package cmd

import (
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
