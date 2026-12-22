package pkg

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func writeApp(t *testing.T, plist []byte) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "TestApp.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), plist, 0644); err != nil {
		t.Fatal(err)
	}
	return app
}

// Arrays, nested dictionaries and booleans precede the wanted keys.
const mixedXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key>
			<string>Text</string>
			<key>LSItemContentTypes</key>
			<array><string>public.plain-text</string></array>
		</dict>
	</array>
	<key>LSUIElement</key>
	<true/>
	<key>LSMinimumSystemVersion</key>
	<integer>12</integer>
	<key>CFBundleIdentifier</key>
	<string>org.example.Sample</string>
	<key>CFBundleShortVersionString</key>
	<string>2.3.4</string>
	<key>CFBundleVersion</key>
	<string>502</string>
</dict>
</plist>`

// The same values in bplist00 form, with a non-ASCII CFBundleName.
const mixedBinary = "62706c6973743030d6010203040506070e0f1011125f1015434642756e646c65446f63756d656e7454797065735b4c535549456c656d656e745f1012434642756e646c654964656e7469666965725f101a434642756e646c6553686f727456657273696f6e537472696e675f100f434642756e646c6556657273696f6e5c434642756e646c654e616d65a108d2090a0b0c5f1010434642756e646c65547970654e616d655f10124c534974656d436f6e74656e7454797065735454657874a10d5f10117075626c69632e706c61696e2d74657874095f10126f72672e6578616d706c652e53616d706c6555322e332e345335303266005300e4006d0070006c006500080015002d0039004e006b007d008a008c009100a400b900be00c000d400d500ea00f000f40000000000000201000000000000001300000000000000000000000000000101"

func TestParseInfoPlist(t *testing.T) {
	binary, err := hex.DecodeString(mixedBinary)
	if err != nil {
		t.Fatal(err)
	}
	want := BundleInfo{"org.example.Sample", "2.3.4", "502"}
	for name, plist := range map[string][]byte{"xml": []byte(mixedXML), "binary": binary} {
		got, err := ParseInfoPlist(writeApp(t, plist))
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v; want %+v", name, got, err, want)
		}
	}
	values, err := binaryPlistStrings(binary)
	if err != nil || values["CFBundleName"] != "Sämple" {
		t.Errorf("UTF-16 string: got %q, %v", values["CFBundleName"], err)
	}
	if _, err := binaryPlistStrings(binary[:len(binary)-1]); err == nil {
		t.Error("accepted a truncated binary plist")
	}
}

func TestAppVersion(t *testing.T) {
	app := writeApp(t, []byte(mixedXML))
	got, err := AppVersion(app)
	if err != nil || got != "2.3.4" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestParseInfoPlistMissingInfo(t *testing.T) {
	app := writeApp(t, []byte(`<plist version="1.0"><dict><key>CFBundleName</key><string>TestApp</string></dict></plist>`))
	if _, err := ParseInfoPlist(app); err == nil || err.Error() != "CFBundleIdentifier not found in Info.plist" {
		t.Errorf("expected missing CFBundleIdentifier, got %v", err)
	}
	if _, err := ParseInfoPlist(t.TempDir()); err == nil {
		t.Error("accepted a directory without Info.plist")
	}
}

// Expected values come from pkgbuild --component on macOS 27.3.
func TestPackageVersion(t *testing.T) {
	for short, want := range map[string]string{
		"":        "0",
		"2.3.4":   "2.3.4",
		"1":       "1.0.0",
		"1.2":     "1.2.0",
		"1.2.3.4": "1.2.3",
		"2.5b1":   "2.5.0",
		"1..2":    "1.0.2",
		"abc":     "0.0.0",
		" 3.1":    "0.0.0",
		"v2":      "0.0.0",
	} {
		if got := PackageVersion(short); got != want {
			t.Errorf("PackageVersion(%q) = %q, want %q", short, got, want)
		}
	}
}
