package pkg

import (
	"fmt"
	"os"
	"path/filepath"
)

// CopyVendorPackage writes the vendor .pkg at src to dest without rewriting
// it. src may be a host .pkg or Image.dmg:Name.pkg.
func CopyVendorPackage(src, dest string, sess *ArchiveSession) error {
	if sess != nil {
		resolved, err := sess.Resolve(src)
		if err != nil {
			return err
		}
		src = resolved
	} else if IsRemote(src) {
		return fmt.Errorf("%s: URL source needs an open session", src)
	}
	var (
		data []byte
		err  error
	)
	if image, inner, ok := SplitDMG(src); ok {
		if inner == "" {
			return fmt.Errorf("%s: no pkg path", image)
		}
		data, err = readDMGPkgBytes(image, inner, sess)
		if err != nil {
			return err
		}
		if sess != nil {
			if err := sess.dmgs.unchanged(image); err != nil {
				return err
			}
		}
	} else {
		data, err = os.ReadFile(src)
		if err != nil {
			return err
		}
	}
	Tracef("passthrough %s -> %s", src, dest)
	return writeFileAtomic(dest, data, 0644)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, ".crate-pkg-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
