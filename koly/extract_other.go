//go:build !darwin

package koly

import (
	"os"
	"path/filepath"
)

func writeExtractAttrs(path string, attrs map[string][]byte) error {
	data := encodeAppleDouble(attrs)
	side := filepath.Join(filepath.Dir(path), "._"+filepath.Base(path))
	return os.WriteFile(side, data, 0644)
}
