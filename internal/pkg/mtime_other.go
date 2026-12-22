//go:build !darwin && !linux

package pkg

import (
	"os"
	"time"
)

// SetMtime sets path's modification time. Symlinks are updated without
// following the target when the platform supports it.
func SetMtime(path string, mtime time.Time, symlink bool) error {
	if symlink {
		return nil
	}
	return os.Chtimes(path, mtime, mtime)
}
