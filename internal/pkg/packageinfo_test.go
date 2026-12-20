package pkg

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWritePackageInfo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "PackageInfo")
	bundles := []Bundle{
		{Path: "./R&D.app", BundleInfo: BundleInfo{"org.example.a<b>", "1.0", "7"}},
		{Path: "./R&D.app/Contents/PlugIns/P.bundle", BundleInfo: BundleInfo{Identifier: "org.example.p"}, Nested: true},
		{Path: "./Tools.framework", BundleInfo: BundleInfo{Identifier: "org.example.f"}},
	}
	want := NewPackageInfo(`com.example."quoted"&'more'`, "1.0<beta>", "/Library/Acme & Tools",
		PayloadInfo{NumberOfFiles: 10, InstallKBytes: 1024}, bundles)
	if err := WritePackageInfo(path, want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got PackageInfo
	if err := xml.Unmarshal(data, &got); err != nil {
		t.Fatalf("PackageInfo is not well-formed: %v\n%s", err, data)
	}
	got.XMLName = want.XMLName
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\ngot  %+v\nwant %+v", got, want)
	}
	ids := func(l BundleList) (s []string) {
		for _, b := range l.Bundles {
			s = append(s, b.ID)
		}
		return s
	}
	if got := ids(got.UpgradeBundle); !reflect.DeepEqual(got, []string{"org.example.a<b>", "org.example.f"}) {
		t.Errorf("upgrade-bundle %q: nested bundles must be excluded", got)
	}
	if got := ids(got.StrictIdentifier); !reflect.DeepEqual(got, []string{"org.example.a<b>"}) {
		t.Errorf("strict-identifier %q: only .app bundles qualify", got)
	}
	if got.Overwrite != "true" || got.Relocatable != "false" || got.PostInstallAction != "none" {
		t.Errorf("unexpected defaults: %+v", got)
	}
}

func TestRules(t *testing.T) {
	bundles := []Bundle{
		{Path: "./A.app", BundleInfo: BundleInfo{Identifier: "org.example.a"}},
		{Path: "./A.app/Contents/PlugIns/P.bundle", BundleInfo: BundleInfo{Identifier: "org.example.p"}, Nested: true},
		{Path: "./B.framework", BundleInfo: BundleInfo{Identifier: "org.example.b"}},
	}
	ids := func(l BundleList) (s []string) {
		for _, b := range l.Bundles {
			s = append(s, b.ID)
		}
		return s
	}
	info := newPackageInfo("x", "1", "/Applications", PayloadInfo{}, bundles, nil, Rules{
		PostInstallAction: "restart", Auth: "none", KeepPermissions: true, Relocatable: true,
		NoVersionCheck: true, BundleOverwrite: "update", NoStrictIdentifier: true,
	})
	if info.PostInstallAction != "restart" || info.Auth != "none" || info.Overwrite != "false" {
		t.Errorf("attributes: %+v", info)
	}
	top := []string{"org.example.a", "org.example.b"}
	if ids(info.BundleVersion) != nil || ids(info.UpgradeBundle) != nil || ids(info.StrictIdentifier) != nil ||
		!reflect.DeepEqual(ids(info.UpdateBundle), top) || !reflect.DeepEqual(ids(info.Relocate), top) {
		t.Errorf("bundle rules: %+v", info)
	}
	info = newPackageInfo("x", "1", "/Applications", PayloadInfo{}, bundles, nil, Rules{BundleOverwrite: "none"})
	if ids(info.UpgradeBundle) != nil || ids(info.UpdateBundle) != nil || !reflect.DeepEqual(ids(info.BundleVersion), top) {
		t.Errorf("overwrite none: %+v", info)
	}
	if err := (Rules{}).Validate(); err != nil {
		t.Error(err)
	}
	for _, r := range []Rules{{PostInstallAction: "reboot"}, {Auth: "admin"}, {BundleOverwrite: "atomic-update"}} {
		if r.Validate() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}
