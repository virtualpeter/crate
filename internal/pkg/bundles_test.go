package pkg

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFindBundles(t *testing.T) {
	root := t.TempDir()
	plist := func(path, id string) {
		t.Helper()
		body := `<plist version="1.0"><dict><key>CFBundleShortVersionString</key><string>1</string>`
		if id != "" {
			body += `<key>CFBundleIdentifier</key><string>` + id + `</string>`
		}
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body+`</dict></plist>`), 0644); err != nil {
			t.Fatal(err)
		}
	}
	plist("A.app/Contents/Info.plist", "org.a")
	plist("A.app/Contents/PlugIns/Q.bundle/Contents/Info.plist", "org.q")
	plist("A.app/Contents/Frameworks/N.framework/Versions/A/Resources/Info.plist", "org.n")
	if err := os.Symlink("Versions/A/Resources", filepath.Join(root, "A.app/Contents/Frameworks/N.framework/Resources")); err != nil {
		t.Fatal(err)
	}
	plist("G.framework/Versions/A/Resources/Info.plist", "org.g")
	plist("Flat/Info.plist", "org.flat")
	plist("sub/C.app/Contents/Info.plist", "org.c")
	plist("NoID.app/Contents/Info.plist", "")

	got, err := FindBundles(root)
	if err != nil {
		t.Fatal(err)
	}
	type summary struct {
		path, id  string
		nested    bool
		strictApp bool
	}
	var have []summary
	for _, b := range got {
		have = append(have, summary{b.Path, b.Identifier, b.Nested, b.isApp()})
	}
	// pkgbuild --root reported the same bundles for this layout.
	want := []summary{
		{"./A.app", "org.a", false, true},
		{"./A.app/Contents/Frameworks/N.framework", "org.n", true, false},
		{"./A.app/Contents/PlugIns/Q.bundle", "org.q", true, false},
		{"./Flat", "org.flat", false, false},
		{"./G.framework/Versions/A", "org.g", false, false},
		{"./sub/C.app", "org.c", false, true},
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("bundles:\ngot  %v\nwant %v", have, want)
	}
}
