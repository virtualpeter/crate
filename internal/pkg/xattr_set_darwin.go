//go:build darwin

package pkg

import (
	"syscall"
	"unsafe"
)

// SetXattr writes a native extended attribute without following symlinks.
func SetXattr(path, name string, value []byte) error {
	return setXattrForTest(path, name, value)
}

func setXattrForTest(path, name string, value []byte) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	var src uintptr
	if len(value) > 0 {
		src = uintptr(unsafe.Pointer(&value[0]))
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_SETXATTR, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)), src, uintptr(len(value)), 0, xattrNoFollow)
	if errno != 0 {
		return errno
	}
	return nil
}
