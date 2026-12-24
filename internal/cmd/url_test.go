package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crate/internal/pkg"
	"github.com/virtualpeter/koly"
)

func TestURLArchiveCommands(t *testing.T) {
	dir := t.TempDir()
	dmg := koly.SampleImage("hfs")
	xipPath := filepath.Join(dir, "Sample.xip")
	if err := pkg.WriteSampleXIP(xipPath); err != nil {
		t.Fatal(err)
	}
	xip, err := os.ReadFile(xipPath)
	if err != nil {
		t.Fatal(err)
	}
	aeaPath := filepath.Join(dir, "Sample.aea")
	if err := pkg.WriteSampleAEA(aeaPath); err != nil {
		t.Fatal(err)
	}
	aea, err := os.ReadFile(aeaPath)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/Sample.dmg", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(dmg) })
	mux.HandleFunc("/Sample.xip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(xip) })
	mux.HandleFunc("/Sample.aea", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(aea) })
	mux.HandleFunc("/tool", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "#!/bin/sh\n") })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, name := range []string{"Sample.dmg", "Sample.xip", "Sample.aea"} {
		url := srv.URL + "/" + name
		if err := ListCommand([]string{url}); err != nil {
			t.Fatalf("ls %s: %v", name, err)
		}
		if err := VersionCommand([]string{url}); err != nil {
			t.Fatalf("version %s: %v", name, err)
		}
		if err := VerifyCommand([]string{url}); err != nil {
			t.Fatalf("verify %s: %v", name, err)
		}
		out := filepath.Join(dir, name+"-out")
		if err := os.Mkdir(out, 0755); err != nil {
			t.Fatal(err)
		}
		if err := ExtractCommand([]string{url, out}); err != nil {
			t.Fatalf("extract %s: %v", name, err)
		}
		pkgPath := filepath.Join(dir, name+".pkg")
		if err := BuildCommand([]string{"--app", url, "--output", pkgPath}); err != nil {
			t.Fatalf("build %s: %v", name, err)
		}
		if _, err := os.Stat(pkgPath); err != nil {
			t.Fatal(err)
		}
	}

	keep := filepath.Join(dir, "kept.dmg")
	if err := ListCommand([]string{"--save=" + keep, srv.URL + "/Sample.dmg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}

	localDMG := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(localDMG, dmg, 0644); err != nil {
		t.Fatal(err)
	}
	if err := ListCommand([]string{"--save", localDMG}); err == nil || !strings.Contains(err.Error(), "--save") {
		t.Fatalf("local --save: %v", err)
	}

	binPkg := filepath.Join(dir, "tool.pkg")
	if err := BuildCommand([]string{"--binary", srv.URL + "/tool", "--id", "com.example.tool", "--output", binPkg}); err != nil {
		t.Fatal(err)
	}

	cfg := filepath.Join(dir, "crate.json")
	body := `{
  "com.example.sample": {
    "app": { "src": "` + srv.URL + `/Sample.dmg:Sample.app", "dest": "/Applications" },
    "version": "1.2.3"
  }
}`
	if err := os.WriteFile(cfg, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	jsonPkg := filepath.Join(dir, "json.pkg")
	if err := BuildCommand([]string{"--config", cfg, "--output", jsonPkg}); err != nil {
		t.Fatal(err)
	}
}

func TestTraceListURL(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "Sample.dmg")
	if err := os.WriteFile(image, koly.SampleImage("hfs"), 0644); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	err = ListCommand([]string{"--trace", srv.URL + "/Sample.dmg"})
	_ = w.Close()
	os.Stderr = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	pkg.SetTrace(false)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "GET ") {
		t.Fatalf("trace missing GET: %s", text)
	}
	if !strings.Contains(text, "open dmg") {
		t.Fatalf("trace missing open: %s", text)
	}
}
