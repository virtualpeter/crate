package pkg

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/virtualpeter/koly"
)

func TestSplitRemote(t *testing.T) {
	raw, inner, ok := SplitRemote("https://example.com/App.dmg")
	if !ok || raw != "https://example.com/App.dmg" || inner != "" {
		t.Fatalf("plain: %q %q %v", raw, inner, ok)
	}
	raw, inner, ok = SplitRemote("https://example.com/App.dmg:Sample.app")
	if !ok || raw != "https://example.com/App.dmg" || inner != "Sample.app" {
		t.Fatalf("inner: %q %q %v", raw, inner, ok)
	}
	if _, _, ok := SplitRemote("/tmp/App.dmg"); ok {
		t.Fatal("local path treated as remote")
	}

	image, inner, ok := SplitDMG("https://example.com/App.dmg:Sample.app")
	if !ok || image != "https://example.com/App.dmg" || inner != "Sample.app" {
		t.Fatalf("SplitDMG: %q %q %v", image, inner, ok)
	}
	archive, inner, ok := SplitXIP("http://example.com/Xcode.xip:Xcode.app")
	if !ok || archive != "http://example.com/Xcode.xip" || inner != "Xcode.app" {
		t.Fatalf("SplitXIP: %q %q %v", archive, inner, ok)
	}
	archive, inner, ok = SplitAEA("https://example.com/Xcode.aea:Xcode.app")
	if !ok || archive != "https://example.com/Xcode.aea" || inner != "Xcode.app" {
		t.Fatalf("SplitAEA: %q %q %v", archive, inner, ok)
	}
	if _, _, ok := SplitXIP("https://example.com/App.dmg"); ok {
		t.Fatal("dmg URL treated as xip")
	}
}

func TestFetchSessionSaveAndDelete(t *testing.T) {
	body := koly.SampleImage("hfs")
	mux := http.NewServeMux()
	mux.HandleFunc("/Sample.dmg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="Kept.dmg"`)
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/Sample.dmg", http.StatusFound)
	})
	mux.HandleFunc("/missing.dmg", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sess := NewArchiveSession()
	local, err := sess.Resolve(srv.URL + "/Sample.dmg:Sample.app")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(local, ".dmg:Sample.app") {
		t.Fatalf("resolved %q", local)
	}
	again, err := sess.Resolve(srv.URL + "/Sample.dmg")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSuffix(local, ":Sample.app") != again {
		t.Fatalf("session fetched twice: %q vs %q", local, again)
	}
	info, err := sess.ParseInfoPlist(srv.URL + "/Sample.dmg")
	if err != nil {
		t.Fatal(err)
	}
	if info.Identifier != "com.example.sample" {
		t.Fatalf("id=%q", info.Identifier)
	}
	temp := strings.TrimSuffix(local, ":Sample.app")
	if err := sess.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("temp download kept: %v", err)
	}

	redir := NewArchiveSession()
	got, err := redir.Resolve(srv.URL + "/redirect")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatal(err)
	}
	redir.Close()

	missing := NewArchiveSession()
	if _, err := missing.Resolve(srv.URL + "/missing.dmg"); err == nil {
		t.Fatal("404 accepted")
	}
	missing.Close()

	sniff := NewArchiveSession()
	path, err := sniff.Resolve(srv.URL + "/download")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, ".dmg") {
		t.Fatalf("sniff path %q", path)
	}
	if _, _, ok := SplitDMG(path); !ok {
		t.Fatalf("sniffed file is not a dmg: %s", path)
	}
	sniff.Close()

	dir := t.TempDir()
	keep := filepath.Join(dir, "saved.dmg")
	save := NewArchiveSession()
	save.SetSave(SaveOption{Set: true, Path: keep})
	if _, err := save.Resolve(srv.URL + "/Sample.dmg"); err != nil {
		t.Fatal(err)
	}
	if err := save.Finish(); err != nil {
		t.Fatal(err)
	}
	gotBody, err := os.ReadFile(keep)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBody) != string(body) {
		t.Fatal("saved bytes differ")
	}

	localSave := NewArchiveSession()
	localSave.SetSave(SaveOption{Set: true})
	if err := localSave.Finish(); err == nil || !strings.Contains(err.Error(), "--save") {
		t.Fatalf("local --save: %v", err)
	}
}

func TestSaveNameDisposition(t *testing.T) {
	d := &download{url: "https://example.com/download", disposition: "App.dmg", ext: ".dmg"}
	name, err := saveName(SaveOption{Set: true}, d, "com.example.app", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if name != "App.dmg" {
		t.Fatalf("name=%q", name)
	}
	name, err = saveName(SaveOption{Set: true}, &download{url: "https://example.com/get", ext: ".dmg"}, "com.example.app", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if name != "com.example.app-1.2.3.dmg" {
		t.Fatalf("generated %q", name)
	}
}

func TestTraceFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	SetTrace(true)
	sess := NewArchiveSession()
	_, fetchErr := sess.Resolve(srv.URL + "/file.bin")
	sess.Close()
	SetTrace(false)
	_ = w.Close()
	os.Stderr = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	if fetchErr != nil {
		t.Fatal(fetchErr)
	}
	text := string(out)
	if !strings.Contains(text, "GET ") {
		t.Fatalf("trace missing GET: %s", text)
	}
	if !strings.Contains(text, " crate[") {
		t.Fatalf("trace missing syslog ident: %s", text)
	}
}
