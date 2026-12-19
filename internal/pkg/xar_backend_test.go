package pkg

import (
	"runtime"
	"testing"
)

func TestXARBackendSelection(t *testing.T) {
	selectBackend := func(request string, want BackendType) {
		t.Helper()
		t.Setenv("CRATE_XAR_BACKEND", request)
		b, got, err := GetXARBackend()
		if want == "" {
			if err == nil || b != nil || got != "" {
				t.Fatalf("request %q silently selected %q", request, got)
			}
			return
		}
		if err != nil || b == nil || got != want {
			t.Fatalf("request %q: got %q, %v; want %q", request, got, err, want)
		}
	}
	selectBackend("unknown", "")
	selectBackend("", BackendXardoz)
	selectBackend("xardoz", BackendXardoz)
	if _, err := NewLibxarBackend(); err == nil {
		selectBackend("libxar", BackendLibxar)
	}
	// An explicit native request never falls back to Go.
	t.Setenv("PATH", t.TempDir())
	selectBackend("", BackendXardoz)
	selectBackend("libxar", "")
}

func TestBOMBackendSelection(t *testing.T) {
	for _, request := range []string{"", "gobom"} {
		t.Setenv("CRATE_BOM_BACKEND", request)
		if path, err := mkbomPath(); err != nil || path != "" {
			t.Errorf("request %q selected %q, %v; want gobom", request, path, err)
		}
	}
	t.Setenv("CRATE_BOM_BACKEND", "mkbom")
	path, err := mkbomPath()
	if runtime.GOOS == "darwin" {
		if _, lookErr := findMkBOM(); lookErr == nil && (err != nil || path == "") {
			t.Errorf("explicit mkbom: %q, %v", path, err)
		}
	} else if err == nil {
		t.Error("mkbom accepted outside macOS")
	}
}
