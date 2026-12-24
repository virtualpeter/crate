package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"crate/internal/pkg"
)

func TestAEAListExtractBuild(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Sample.aea")
	if err := pkg.WriteSampleAEA(archive); err != nil {
		t.Fatal(err)
	}
	if err := ListCommand([]string{archive}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := os.Mkdir(out, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractCommand([]string{archive, out}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "Sample.app", "Contents", "Info.plist")); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCommand([]string{archive}); err != nil {
		t.Fatal(err)
	}
	if err := VersionCommand([]string{archive}); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(dir, "sample.pkg")
	if err := BuildCommand([]string{"--app", archive, "--output", pkgPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pkgPath); err != nil {
		t.Fatal(err)
	}
}
