package koly

import (
	"fmt"
	"os"
	"path/filepath"
)

// Extract writes the volume path name to dest. dest is the destination
// file or directory path on the host.
func (v *Volume) Extract(name, dest string) error {
	info, err := v.Lstat(name)
	if err != nil {
		return err
	}
	return v.extract(name, dest, info, map[uint64]string{})
}

func (v *Volume) extract(name, dest string, info Info, links map[uint64]string) error {
	switch {
	case info.Mode&os.ModeSymlink != 0:
		target, err := v.Readlink(name)
		if err != nil {
			return err
		}
		return os.Symlink(target, dest)
	case info.IsDir():
		if err := os.MkdirAll(dest, 0755); err != nil {
			return err
		}
		entries, err := v.ReadDir(name)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := v.extract(joinVol(cleanVolPath(name), e.Name), filepath.Join(dest, e.Name), e, links); err != nil {
				return err
			}
		}
		if err := os.Chmod(dest, info.Mode.Perm()); err != nil {
			return err
		}
		if err := v.applyMeta(name, dest, info); err != nil {
			return err
		}
		return os.Chtimes(dest, info.ModTime, info.ModTime)
	default:
		if info.Nlink > 1 && info.LinkID != 0 {
			if first, ok := links[info.LinkID]; ok {
				if err := os.Link(first, dest); err != nil {
					return err
				}
				return v.applyMeta(name, dest, info)
			}
			links[info.LinkID] = dest
		}
		data, err := v.ReadFile(name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, info.Mode.Perm()); err != nil {
			return err
		}
		if err := v.applyMeta(name, dest, info); err != nil {
			return err
		}
		return os.Chtimes(dest, info.ModTime, info.ModTime)
	}
}

func (v *Volume) applyMeta(name, dest string, info Info) error {
	attrs, err := v.Xattrs(name)
	if err != nil {
		return err
	}
	if len(attrs) == 0 {
		return nil
	}
	return writeExtractAttrs(dest, attrs)
}

// ExtractImage opens path and extracts name to dest. If name is empty,
// the sole .app bundle is extracted, or the sole .pkg when the volume
// has no app.
func ExtractImage(imagePath, name, dest string) error {
	img, err := Open(imagePath)
	if err != nil {
		return err
	}
	defer img.Close()
	vol, err := img.Volume()
	if err != nil {
		return err
	}
	if name == "" || name == "/" {
		apps, err := vol.Apps()
		if err != nil {
			return err
		}
		switch len(apps) {
		case 1:
			name = apps[0]
		case 0:
			pkgs, err := vol.Pkgs()
			if err != nil {
				return err
			}
			switch len(pkgs) {
			case 0:
				name = "/"
			case 1:
				name = pkgs[0]
			default:
				return fmt.Errorf("%s contains several pkgs: %v", imagePath, pkgs)
			}
		default:
			return fmt.Errorf("%s contains several apps: %v", imagePath, apps)
		}
	}
	info, err := vol.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, info.Name)
		}
	} else if filepath.Base(dest) != info.Name && info.Name != "/" {
		dest = filepath.Join(dest, info.Name)
	}
	return vol.Extract(name, dest)
}
