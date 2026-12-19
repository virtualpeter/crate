package pkg

import "strings"

// Bundle is a bundle found in the payload, as pkgbuild records it.
type Bundle struct {
	Path string // payload path, e.g. "./Sample.app"
	BundleInfo
	Nested bool // inside another bundle
}

// FindBundles infers the bundle components of a directory tree as pkgbuild
// --root does; see manifest.bundles.
func FindBundles(root string) ([]Bundle, error) {
	m, err := scanDirectory(root, false)
	if err != nil {
		return nil, err
	}
	return m.bundles()
}

// isApp reports whether pkgbuild applies strict-identifier to the bundle.
func (b Bundle) isApp() bool {
	return strings.HasSuffix(b.Path, ".app")
}
