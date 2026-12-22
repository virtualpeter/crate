package c1p0

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestPackageArchive(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "odd"), []byte("abc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "zero"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	count, size, err := CreatePackageArchive(root, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 || size != 512 || int64(buf.Len()) != size {
		t.Fatalf("count=%d, padded size=%d, actual=%d", count, size, buf.Len())
	}
	for _, entry := range []struct{ name, data string }{
		{".", ""}, {"./odd", "abc"}, {"./zero", ""}, {"TRAILER!!!", ""},
	} {
		header := buf.Next(76)
		if len(header) != 76 || string(header[:6]) != "070707" || string(header[24:36]) != "000000000000" {
			t.Fatalf("invalid odc header or ownership for %s: %q", entry.name, header)
		}
		if string(header[59:]) != fmt.Sprintf("%06o%011o", len(entry.name)+1, len(entry.data)) {
			t.Fatalf("wrong name or data length for %s: %q", entry.name, header[59:])
		}
		want := entry.name + "\x00" + entry.data
		if got := string(buf.Next(len(want))); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if len(bytes.Trim(buf.Bytes(), "\x00")) != 0 {
		t.Fatal("nonzero padding after trailer")
	}
}

func TestEntryOwners(t *testing.T) {
	entries := []Entry{
		{Name: ".", Mode: syscall.S_IFDIR | 0755, UID: 0, GID: 80},
		{Name: "./file", Mode: syscall.S_IFREG | 0644, Size: 1, UID: 0, GID: 20},
	}
	var buf bytes.Buffer
	if _, err := WritePackageArchive(&buf, entries, func(int) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("x")), nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := string(buf.Bytes()[24:36]); got != "000000000120" {
		t.Fatalf("root owner %q, want 0/80", got)
	}
	rest := buf.Bytes()[76+2:]
	if got := string(rest[24:36]); got != "000000000024" {
		t.Fatalf("file owner %q, want 0/20", got)
	}
}

func TestLinksAndModes(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	path := func(s string) string { return filepath.Join(root, s) }
	must(os.Mkdir(path("dir"), 0755))
	must(os.Chmod(path("dir"), 0777|os.ModeSticky))
	must(os.WriteFile(path("a"), []byte("abc"), 0600))
	must(os.Link(path("a"), path("dir/b")))
	must(os.Link(path("a"), filepath.Join(t.TempDir(), "outside")))
	must(os.Chmod(path("a"), 0750|os.ModeSetuid|os.ModeSetgid))
	must(os.WriteFile(path("other"), []byte("abc"), 0600))
	must(os.Symlink("../missing", path("dir/alias")))
	var buf bytes.Buffer
	count, size, err := CreatePackageArchive(root, &buf)
	must(err)
	if count != 6 || size != 1024 || int64(buf.Len()) != size {
		t.Fatalf("count %d size %d wrote %d", count, size, buf.Len())
	}
	ids := make(map[string]string)
	for _, want := range []struct {
		name, body string
		links      int
	}{
		{".", "", 5}, {"./a", "abc", 2}, {"./dir", "", 4},
		{"./dir/alias", "../missing", 1}, {"./dir/b", "abc", 2}, {"./other", "abc", 1},
	} {
		h := buf.Next(76)
		info, err := os.Lstat(path(want.name))
		must(err)
		mode := info.Sys().(*syscall.Stat_t).Mode
		if len(h) != 76 || string(h[18:42]) != fmt.Sprintf("%06o000000000000%06o", mode, want.links) ||
			string(h[59:]) != fmt.Sprintf("%06o%011o", len(want.name)+1, len(want.body)) {
			t.Fatalf("%s: bad mode, ownership, links or size in %q", want.name, h)
		}
		ids[want.name] = string(h[6:18])
		if body := want.name + "\x00" + want.body; string(buf.Next(len(body))) != body {
			t.Fatalf("bad name or contents for %s", want.name)
		}
	}
	if ids["./a"] != ids["./dir/b"] || ids["./a"] == ids["./other"] {
		t.Fatalf("wrong hard-link identities: %v", ids)
	}
}

func TestHeaderLimits(t *testing.T) {
	var buf bytes.Buffer
	w := archiveWriter{out: &buf}
	e := record{name: strings.Repeat("a", 1<<18-2), mode: 0o107777, size: 1<<33 - 1, mtime: 1<<33 - 1,
		object: &identity{id: 1<<36 - 1, links: 1<<18 - 1}}
	if err := w.header(e); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 76+len(e.name)+1 || string(buf.Bytes()[6:18]) != "777777777777" || string(buf.Bytes()[48:76]) != strings.Repeat("7", 28) {
		t.Fatal("maximum octal fields changed the header width or were truncated")
	}
	for name, overflow := range map[string]func(*record){
		"name including NUL": func(e *record) { e.name += "x" },
		"identity":           func(e *record) { e.object.id++ },
		"link count":         func(e *record) { e.object.links++ },
		"mode":               func(e *record) { e.mode = 1 << 18 },
		"uid":                func(e *record) { e.uid = 1 << 18 },
		"gid":                func(e *record) { e.gid = 1 << 18 },
		"8 GiB":              func(e *record) { e.size++ },
		"negative size":      func(e *record) { e.size = -1 },
		"time":               func(e *record) { e.mtime++ },
		"pre-epoch":          func(e *record) { e.mtime = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad, id := e, *e.object
			bad.object = &id
			overflow(&bad)
			buf.Reset()
			if err := w.header(bad); err == nil || buf.Len() != 0 {
				t.Error("invalid field was emitted")
			}
		})
	}
}

func TestBlockBoundary(t *testing.T) {
	root := t.TempDir()
	// Root (78), "./a" header and name (80), and trailer (87) total 245.
	for _, n := range []int{266, 267, 268} {
		if err := os.WriteFile(filepath.Join(root, "a"), make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		count, size, err := CreatePackageArchive(root, &buf)
		if err != nil {
			t.Fatal(err)
		}
		want := int64(512)
		if n > 267 {
			want = 1024
		}
		if count != 2 || size != want || int64(buf.Len()) != want {
			t.Fatalf("body %d: count %d size %d wrote %d, want 2 entries and %d bytes", n, count, size, buf.Len(), want)
		}
	}
}

type failingWriter struct {
	remaining int
	err       error
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return w.remaining, w.err
	}
	w.remaining -= len(p)
	return len(p), nil
}

func TestArchiveWriteErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("absent", filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	// Fail inside the root header, file, symlink, trailer and final padding.
	for _, pos := range []int{1, 159, 243, 260, 511} {
		for _, err := range []error{nil, io.ErrClosedPipe} {
			want := err
			if want == nil {
				want = io.ErrShortWrite
			}
			n, size, got := CreatePackageArchive(root, &failingWriter{pos, err})
			if n != 0 || size != 0 || !errors.Is(got, want) {
				t.Fatalf("failure at %d: got %d, %d, %v; want %v", pos, n, size, got, want)
			}
		}
	}
}

type readCloser struct {
	io.Reader
	err error
}

func (r readCloser) Close() error { return r.err }

func TestWriteEntries(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "a"), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if _, _, err := CreatePackageArchive(root, &want); err != nil {
		t.Fatal(err)
	}
	entries, err := scan(root)
	if err != nil {
		t.Fatal(err)
	}
	contents := func(data string, closeErr error) func(int) (io.ReadCloser, error) {
		return func(int) (io.ReadCloser, error) { return readCloser{strings.NewReader(data), closeErr}, nil }
	}
	var got bytes.Buffer
	if _, err := WritePackageArchive(&got, entries, contents("abc", nil)); err != nil || !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf("entry archive differs from directory archive: %v", err)
	}
	closeErr := errors.New("changed")
	for name, open := range map[string]func(int) (io.ReadCloser, error){
		"short": contents("ab", nil), "long": contents("abcd", nil), "close": contents("abc", closeErr),
	} {
		if _, err := WritePackageArchive(io.Discard, entries, open); err == nil {
			t.Errorf("%s: accepted bad contents", name)
		}
	}
	for name, bad := range map[string][]Entry{
		"empty":     nil,
		"no root":   entries[1:],
		"orphan":    {entries[0], {Name: "./x/y", Mode: syscall.S_IFREG}},
		"unrooted":  {entries[0], {Name: "x", Mode: syscall.S_IFREG}},
		"duplicate": {entries[0], {Name: "./d", Mode: syscall.S_IFDIR}, {Name: "./d", Mode: syscall.S_IFDIR}},
		"device":    {entries[0], {Name: "./d", Mode: syscall.S_IFCHR}},
	} {
		if _, err := WritePackageArchive(io.Discard, bad, contents("", nil)); err == nil {
			t.Errorf("%s: accepted invalid entries", name)
		}
	}
}

func TestUnsupportedInput(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, link + "/"} {
		if _, _, err := CreatePackageArchive(path, io.Discard); err == nil {
			t.Errorf("accepted unsupported input %s", path)
		}
	}
}
