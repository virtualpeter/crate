package koly

import (
	"fmt"
	"os"
)

// Verify opens path and checks that the image is fully readable.
func Verify(path string) error {
	img, err := Open(path)
	if err != nil {
		return err
	}
	defer img.Close()
	return img.Verify()
}

// Verify decodes every mapped run, then walks every volume and reads
// directories, files, symlinks and xattrs.
func (img *Image) Verify() error {
	if _, err := img.Partitions(); err != nil {
		return err
	}
	for ti, tab := range img.tables {
		for ri, run := range tab.runs {
			want := int(run.count) * sectorSize
			if zeroRun(run.kind) {
				if want == 0 {
					continue
				}
				buf := make([]byte, sectorSize)
				off := int64(tab.first+run.first) * sectorSize
				if _, err := img.ReadAt(buf, off); err != nil {
					return fmt.Errorf("%s run %d type %#x: %w", tableName(tab, ti), ri, run.kind, err)
				}
				continue
			}
			data, err := img.runBytes(ti, ri, run)
			if err != nil {
				return fmt.Errorf("%s run %d type %#x: %w", tableName(tab, ti), ri, run.kind, err)
			}
			if len(data) != want {
				return fmt.Errorf("%s run %d type %#x: decoded %d bytes, want %d", tableName(tab, ti), ri, run.kind, len(data), want)
			}
		}
	}
	vols, err := img.Volumes()
	if err != nil {
		return err
	}
	for _, vol := range vols {
		if err := vol.verify("/"); err != nil {
			return fmt.Errorf("%s: %w", vol.Name(), err)
		}
	}
	return nil
}

func (v *Volume) verify(name string) error {
	info, err := v.Lstat(name)
	if err != nil {
		return err
	}
	if _, err := v.Xattrs(name); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	switch {
	case info.Mode&os.ModeSymlink != 0:
		if _, err := v.Readlink(name); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	case info.IsDir():
		entries, err := v.ReadDir(name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for _, e := range entries {
			if err := v.verify(joinVol(name, e.Name)); err != nil {
				return err
			}
		}
		return nil
	default:
		data, err := v.ReadFile(name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if info.Size > 0 && int64(len(data)) != info.Size {
			return fmt.Errorf("%s: read %d bytes, want %d", name, len(data), info.Size)
		}
		return nil
	}
}

func tableName(tab blkxTable, i int) string {
	if tab.name != "" {
		return tab.name
	}
	return fmt.Sprintf("table %d", i)
}
