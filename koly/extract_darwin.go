//go:build darwin

package koly

import (
	"os"
	"path/filepath"
)

func writeExtractAttrs(path string, attrs map[string][]byte) error {
	// Native xattrs need unsafe syscall shims, which library modules cannot
	// use. Write AppleDouble sidecars; crate extract restores native
	// attributes on macOS from Volume.Xattrs.
	data := encodeAppleDouble(attrs)
	side := filepath.Join(filepath.Dir(path), "._"+filepath.Base(path))
	return os.WriteFile(side, data, 0644)
}
