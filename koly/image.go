package koly

import (
	"os"
	"path/filepath"
	"strings"
)

// IsImage reports whether path looks like a UDIF disk image. The name need
// not end in .dmg: a koly trailer or encrcdsa header is enough.
func IsImage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() < 512 {
		return false
	}
	var mag [8]byte
	if _, err := f.ReadAt(mag[:], 0); err == nil && string(mag[:]) == "encrcdsa" {
		return true
	}
	if st.Size() >= kolySize {
		var trailer [4]byte
		if _, err := f.ReadAt(trailer[:], st.Size()-kolySize); err == nil && string(trailer[:]) == "koly" {
			return true
		}
	}
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".dmg" || ext == ".img" || ext == ".udif"
}
