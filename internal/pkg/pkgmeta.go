package pkg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/virtualpeter/xardoz"
)

// PackageMeta is the identifier and version recorded in a flat .pkg.
type PackageMeta struct {
	Identifier string
	Version    string
}

// IsPkgSource reports whether src names a flat .pkg, including Image.dmg:Name.pkg.
func IsPkgSource(src string) bool {
	if src == "" {
		return false
	}
	if _, inner, ok := SplitArchive(src); ok {
		return strings.HasSuffix(strings.ToLower(inner), ".pkg")
	}
	return strings.HasSuffix(strings.ToLower(src), ".pkg")
}

// ReadPackageMeta reads identifier and version from a component or
// distribution package. src may be a host .pkg or Image.dmg:Name.pkg.
func ReadPackageMeta(src string) (PackageMeta, error) {
	return readPackageMeta(src, nil)
}

func readPackageMeta(src string, sess *ArchiveSession) (PackageMeta, error) {
	if sess != nil {
		resolved, err := sess.Resolve(src)
		if err != nil {
			return PackageMeta{}, err
		}
		src = resolved
	} else if IsRemote(src) {
		return PackageMeta{}, fmt.Errorf("%s: URL source needs an open session", src)
	}
	if image, inner, ok := SplitDMG(src); ok {
		if inner == "" {
			return PackageMeta{}, fmt.Errorf("%s: no pkg path", image)
		}
		data, err := readDMGPkgBytes(image, inner, sess)
		if err != nil {
			return PackageMeta{}, err
		}
		return parsePackageMeta(image+":"+inner, data)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return PackageMeta{}, err
	}
	return parsePackageMeta(src, data)
}

func readDMGPkgBytes(image, inner string, sess *ArchiveSession) ([]byte, error) {
	cache := newDMGCache()
	if sess != nil {
		cache = sess.dmgs
	} else {
		defer cache.close()
	}
	vol, err := cache.volume(image)
	if err != nil {
		return nil, err
	}
	return vol.ReadFile("/" + strings.TrimPrefix(inner, "/"))
}

// ParsePackageMetaBytes reads identifier and version from flat .pkg bytes.
func ParsePackageMetaBytes(data []byte) (PackageMeta, error) {
	return parsePackageMeta("pkg", data)
}

func parsePackageMeta(name string, data []byte) (PackageMeta, error) {
	a, err := xardoz.OpenReaderAt(bytes.NewReader(data))
	if err != nil {
		return PackageMeta{}, fmt.Errorf("%s: %w", name, err)
	}
	defer a.Close()
	if _, ok := a.Lookup("Distribution"); ok {
		raw, err := a.ReadFile("Distribution")
		if err != nil {
			return PackageMeta{}, fmt.Errorf("%s: %w", name, err)
		}
		meta, err := parseDistribution(raw)
		if err != nil {
			return PackageMeta{}, fmt.Errorf("%s: %w", name, err)
		}
		if meta.Identifier == "" || meta.Version == "" {
			if nested, nerr := nestedPackageInfo(a); nerr == nil {
				if meta.Identifier == "" {
					meta.Identifier = nested.Identifier
				}
				if meta.Version == "" {
					meta.Version = nested.Version
				}
			}
		}
		if meta.Version == "" {
			return PackageMeta{}, fmt.Errorf("%s: package version not found", name)
		}
		return meta, nil
	}
	info, err := componentPackageInfo(a, "PackageInfo")
	if err != nil {
		return PackageMeta{}, fmt.Errorf("%s: %w", name, err)
	}
	if info.Version == "" {
		return PackageMeta{}, fmt.Errorf("%s: package version not found", name)
	}
	return info, nil
}

func nestedPackageInfo(a *xardoz.Archive) (PackageMeta, error) {
	for _, f := range a.Files() {
		if path.Base(f.Name) == "PackageInfo" {
			return componentPackageInfo(a, f.Name)
		}
	}
	return PackageMeta{}, fmt.Errorf("PackageInfo not found")
}

func componentPackageInfo(a *xardoz.Archive, member string) (PackageMeta, error) {
	raw, err := a.ReadFile(member)
	if err != nil {
		return PackageMeta{}, err
	}
	var info PackageInfo
	if err := xml.Unmarshal(raw, &info); err != nil {
		return PackageMeta{}, fmt.Errorf("PackageInfo: %w", err)
	}
	return PackageMeta{Identifier: info.Identifier, Version: info.Version}, nil
}

type distributionXML struct {
	Product struct {
		Version string `xml:"version,attr"`
	} `xml:"product"`
	PkgRefs []pkgRefXML `xml:"pkg-ref"`
}

type pkgRefXML struct {
	ID      string `xml:"id,attr"`
	Version string `xml:"version,attr"`
	File    string `xml:",chardata"`
}

func parseDistribution(raw []byte) (PackageMeta, error) {
	var dist distributionXML
	if err := xml.Unmarshal(raw, &dist); err != nil {
		return PackageMeta{}, fmt.Errorf("Distribution: %w", err)
	}
	meta := PackageMeta{Version: dist.Product.Version}
	var chosen pkgRefXML
	for _, ref := range dist.PkgRefs {
		if ref.ID == "" {
			continue
		}
		if chosen.ID == "" {
			chosen = ref
		}
		if strings.HasPrefix(strings.TrimSpace(ref.File), "#") && ref.Version != "" {
			chosen = ref
			break
		}
		if chosen.Version == "" && ref.Version != "" {
			chosen = ref
		}
	}
	meta.Identifier = chosen.ID
	if meta.Version == "" {
		meta.Version = chosen.Version
	}
	return meta, nil
}

// PkgVersion returns the vendor package version from src.
func PkgVersion(src string) (string, error) {
	meta, err := ReadPackageMeta(src)
	if err != nil {
		return "", err
	}
	return meta.Version, nil
}

// PkgBase returns the vendor package filename from src.
func PkgBase(src string) string {
	return pkgBase(src)
}

func pkgBase(src string) string {
	if _, inner, ok := SplitArchive(src); ok && inner != "" {
		return path.Base(inner)
	}
	return filepath.Base(src)
}
