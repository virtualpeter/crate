package pkg

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAttachSidecarOrder(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hello"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "file"), []byte("nested\n"), 0644); err != nil {
		t.Fatal(err)
	}
	name := "com.example.note"
	if runtime.GOOS == "linux" {
		name = "user.note"
	}
	for _, p := range []string{filepath.Join(root, "hello"), filepath.Join(root, "sub"), filepath.Join(root, "sub", "file")} {
		if err := setXattrForTest(p, name, []byte("v")); err != nil {
			t.Skip(err)
		}
	}
	m, err := scanDirectory(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.attachSidecars(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range m.nodes {
		names = append(names, n.name)
	}
	want := []string{".", "./hello", "./._hello", "./sub", "./sub/file", "./sub/._file", "./._sub"}
	if len(names) != len(want) {
		t.Fatalf("got %q, want %q", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %q, want %q", names, want)
		}
	}
	if m.nodes[0].sidecar {
		t.Fatal("payload root must not get a sidecar")
	}
}
