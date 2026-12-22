package pkg

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Darwin applies umask to new symlinks. Open the link itself, never its target.
func setSymlinkMode(path string, mode os.FileMode) error {
	f, err := os.OpenFile(path, syscall.O_SYMLINK, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Chmod(mode), f.Close())
}

func setSymlinkTime(path string, mtime time.Time) error {
	f, err := os.OpenFile(path, syscall.O_SYMLINK, 0)
	if err != nil {
		return err
	}
	tv := syscall.NsecToTimeval(mtime.UnixNano())
	err = syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
	return errors.Join(err, f.Close())
}

// SetMtime sets path's modification time. Symlinks are updated without
// following the target.
func SetMtime(path string, mtime time.Time, symlink bool) error {
	if symlink {
		return setSymlinkTime(path, mtime)
	}
	return os.Chtimes(path, mtime, mtime)
}
