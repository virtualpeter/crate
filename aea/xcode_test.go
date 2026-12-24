package aea

import (
	"os"
	"strings"
	"testing"
)

func TestXcodeAEA(t *testing.T) {
	path := os.Getenv("CRATE_XCODE_AEA")
	if path == "" {
		t.Skip("set CRATE_XCODE_AEA to a local Xcode .aea")
	}
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	apps, err := a.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || !strings.HasSuffix(apps[0], ".app") {
		t.Fatalf("apps=%v", apps)
	}
	data, err := a.ReadFile(apps[0] + "/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "CFBundleIdentifier") && !strings.Contains(string(data), "bplist") {
		t.Fatalf("Info.plist is %d bytes", len(data))
	}
}
