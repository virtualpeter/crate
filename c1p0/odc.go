package c1p0

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CreatePackageArchive writes the portable ASCII (odc) variant read by macOS
// Installer, with root:wheel ownership. It returns the entry count (including
// ".") and padded uncompressed byte length for PackageInfo. CreateArchive
// remains the standalone newc writer.
func CreatePackageArchive(root string, out io.Writer) (int, int64, error) {
	var count int
	var length int64
	header := func(name string, mode uint32, mtime, size int64) error {
		// ODC fields have fixed octal widths. Use sequential inode numbers so
		// large host inode numbers cannot overflow the six-digit field.
		if count > 0o777777 || len(name)+1 > 0o777777 || size < 0 || size > 0o77777777777 || mtime < 0 || mtime > 0o77777777777 {
			return fmt.Errorf("%s: value exceeds odc header limits", name)
		}
		n, err := fmt.Fprintf(out, "070707%06o%06o%06o%06o%06o%06o%06o%011o%06o%011o%s\x00",
			0, count, mode, 0, 0, 1, 0, mtime, len(name)+1, size, name)
		length += int64(n)
		return err
	}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if name != "." {
			name = "./" + filepath.ToSlash(name)
		}
		mode := uint32(info.Mode().Perm())
		var size int64
		var link string
		switch {
		case info.IsDir():
			mode |= 0o040000
		case info.Mode().IsRegular():
			mode |= 0o100000
			size = info.Size()
		case info.Mode()&os.ModeSymlink != 0:
			mode |= 0o120000
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
			size = int64(len(link))
		default:
			return fmt.Errorf("unsupported file type: %s", name)
		}
		if err := header(name, mode, info.ModTime().Unix(), size); err != nil {
			return err
		}
		count++
		length += size
		// Unlike newc, neither names nor file data have alignment padding.
		if link != "" {
			_, err = io.WriteString(out, link)
			return err
		}
		if size == 0 {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.CopyN(out, f, size)
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	if err := header("TRAILER!!!", 0, 0, 0); err != nil {
		return 0, 0, err
	}
	pad := (512 - length%512) % 512
	if pad != 0 {
		if _, err := out.Write(make([]byte, pad)); err != nil {
			return 0, 0, err
		}
	}
	return count, length + pad, nil
}
