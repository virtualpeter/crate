package pkg

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Linux symlinks have a fixed mode of 0777 and cannot be chmod'd.
func setSymlinkMode(string, os.FileMode) error { return nil }

// utimensat(2) constants, identical on every Linux architecture.
const (
	atFDCWD           = -100
	atSymlinkNoFollow = 0x100
)

func setSymlinkTime(path string, mtime time.Time) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	ts := syscall.NsecToTimespec(mtime.UnixNano())
	times := [2]syscall.Timespec{ts, ts}
	dirfd := atFDCWD
	_, _, errno := syscall.Syscall6(syscall.SYS_UTIMENSAT, uintptr(dirfd),
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&times)), atSymlinkNoFollow, 0, 0)
	if errno != 0 {
		return &os.PathError{Op: "utimensat", Path: path, Err: errno}
	}
	return nil
}

// SetMtime sets path's modification time. Symlinks are updated without
// following the target.
func SetMtime(path string, mtime time.Time, symlink bool) error {
	if symlink {
		return setSymlinkTime(path, mtime)
	}
	return os.Chtimes(path, mtime, mtime)
}
