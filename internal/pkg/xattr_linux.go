//go:build linux

package pkg

import (
	"strings"
	"syscall"
	"unsafe"
)

func listXattr(path string) ([]string, error) {
	n, err := listXattrBuf(path, nil)
	if err != nil || n == 0 {
		return nil, err
	}
	buf := make([]byte, n)
	n, err = listXattrBuf(path, buf)
	if err != nil {
		return nil, err
	}
	return splitXattrNames(buf[:n]), nil
}

func getXattr(path, name string) ([]byte, error) {
	n, err := getXattrBuf(path, name, nil)
	if err != nil || n == 0 {
		return nil, err
	}
	buf := make([]byte, n)
	n, err = getXattrBuf(path, name, buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func listXattrBuf(path string, buf []byte) (int, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return 0, err
	}
	var dest uintptr
	if len(buf) > 0 {
		dest = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, errno := syscall.Syscall(syscall.SYS_LLISTXATTR, uintptr(unsafe.Pointer(p)), dest, uintptr(len(buf)))
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}

func getXattrBuf(path, name string, buf []byte) (int, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return 0, err
	}
	a, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0, err
	}
	var dest uintptr
	if len(buf) > 0 {
		dest = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, errno := syscall.Syscall6(syscall.SYS_LGETXATTR, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)), dest, uintptr(len(buf)), 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}

func keepXattr(name string) bool {
	return strings.HasPrefix(name, "user.") && !SkipXattr(name)
}
