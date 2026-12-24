// SPDX-License-Identifier: MIT

// Package c1p0 reads and writes portable ASCII CPIO payloads for macOS
// Installer and Apple .xip archives.
package c1p0

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Entry describes one archive member for WritePackageArchive.
type Entry struct {
	// Name is "." for the first entry, then "./"-prefixed slash-separated
	// paths. A directory precedes its contents.
	Name string
	// Mode is the Unix st_mode, including the file type bits.
	Mode uint32
	// MTime is the modification time in seconds since the Unix epoch.
	MTime int64
	// Size is the length of a regular file.
	Size int64
	// Target is a symlink's target.
	Target string
	// Inode groups the names of a hard-linked regular file: entries with the
	// same nonzero value share one archive identity. Zero means unlinked.
	Inode uint64
	// NLink, if nonzero, is written as the odc link count. AppleDouble
	// sidecars copy the owner's count instead of using the archive tally.
	NLink uint32
	// Sidecar marks a ._ AppleDouble entry. It does not increment the
	// parent directory's link count, matching pkgbuild.
	Sidecar bool
	// UID and GID are the archive owner. The zero value is root:wheel.
	UID, GID uint32
}

// CreatePackageArchive writes the portable ASCII (odc) variant read by macOS
// Installer, with root:wheel ownership. It returns the entry count (including
// ".") and padded uncompressed byte length for PackageInfo. It preserves Unix
// permissions, including setuid and setgid. Only package trusted, stable trees.
// The caller owns out and is responsible for compression and closing it.
func CreatePackageArchive(root string, out io.Writer) (int, int64, error) {
	if root != "" {
		root = filepath.Clean(root)
	}
	entries, err := scan(root)
	if err != nil {
		return 0, 0, err
	}
	size, err := WritePackageArchive(out, entries, func(i int) (io.ReadCloser, error) {
		return os.OpenFile(filepath.Join(root, filepath.FromSlash(entries[i].Name)), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	})
	if err != nil {
		return 0, 0, err
	}
	return len(entries), size, nil
}

// WritePackageArchive writes entries as an odc archive and returns the
// padded uncompressed length. UID and GID come from each entry; the zero
// value is root:wheel. For each regular file, open(i) supplies exactly
// entries[i].Size bytes; reading fewer or more is an error, as is an error
// from Close. Like pkgbuild, the full contents are repeated at every name
// of a hard-linked file.
func WritePackageArchive(out io.Writer, entries []Entry, open func(i int) (io.ReadCloser, error)) (int64, error) {
	records, err := identify(entries)
	if err != nil {
		return 0, err
	}
	w := &archiveWriter{out: out}
	buf := make([]byte, 256*1024)
	for i, r := range records {
		if err := w.header(r); err != nil {
			return 0, err
		}
		// odc has no inter-record padding.
		switch r.mode & syscall.S_IFMT {
		case syscall.S_IFLNK:
			_, err = w.Write([]byte(r.target))
		case syscall.S_IFREG:
			err = w.file(open, i, r.size, buf)
		}
		if err != nil {
			return 0, fmt.Errorf("%s: %w", r.name, err)
		}
	}
	trailer := record{name: "TRAILER!!!", object: &identity{id: uint64(len(records)), links: 1}}
	if err := w.header(trailer); err != nil {
		return 0, err
	}
	if pad := -w.length & 511; pad != 0 {
		if _, err := w.Write(make([]byte, pad)); err != nil {
			return 0, err
		}
	}
	return w.length, nil
}

type identity struct {
	id, links uint64
}

type record struct {
	name, target string
	mode         uint32
	uid, gid     uint32
	mtime, size  int64
	nlink        uint32
	object       *identity
}

// Count names before writing the first header. Synthetic identities are
// assigned in order, since host device/inode numbers need not fit in odc.
func identify(entries []Entry) ([]record, error) {
	if len(entries) == 0 || entries[0].Name != "." || entries[0].Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return nil, errors.New("c1p0: the first entry must be the directory \".\"")
	}
	dirs := make(map[string]*identity)
	files := make(map[uint64]*identity)
	records := make([]record, len(entries))
	for i, e := range entries {
		r := record{name: e.Name, mode: e.Mode, uid: e.UID, gid: e.GID, mtime: e.MTime, object: &identity{id: uint64(i), links: 1}}
		if i > 0 {
			var parent *identity
			if slash := strings.LastIndexByte(e.Name, '/'); slash > 0 {
				parent = dirs[e.Name[:slash]]
			}
			if len(e.Name) < 3 || e.Name[:2] != "./" || parent == nil || dirs[e.Name] != nil {
				return nil, fmt.Errorf("c1p0: %q must be a unique path below an earlier directory", e.Name)
			}
			if !e.Sidecar {
				parent.links++
			}
		}
		switch e.Mode & syscall.S_IFMT {
		case syscall.S_IFDIR:
			// Darwin counts "." and ".." plus every immediate child.
			r.object.links = 2
			dirs[e.Name] = r.object
		case syscall.S_IFREG:
			r.size = e.Size
			if e.Inode != 0 {
				if first := files[e.Inode]; first != nil {
					if !e.Sidecar {
						first.links++
					}
					r.object = first
				} else {
					files[e.Inode] = r.object
				}
			}
		case syscall.S_IFLNK:
			r.target = e.Target
			r.size = int64(len(e.Target))
		default:
			return nil, fmt.Errorf("unsupported file type: %s", e.Name)
		}
		if e.NLink != 0 {
			r.nlink = e.NLink
		}
		records[i] = r
	}
	return records, nil
}

func scan(root string) ([]Entry, error) {
	type inode struct{ dev, ino uint64 }
	groups := make(map[inode]uint64)
	var entries []Entry
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if name == "." {
			if !info.IsDir() {
				return fmt.Errorf("%s: expected a directory", root)
			}
		} else {
			name = "./" + filepath.ToSlash(name)
		}
		stat := info.Sys().(*syscall.Stat_t)
		e := Entry{Name: name, Mode: uint32(stat.Mode), MTime: info.ModTime().Unix()}
		switch {
		case info.IsDir():
		case info.Mode().IsRegular():
			e.Size = info.Size()
			if stat.Nlink > 1 {
				key := inode{uint64(stat.Dev), uint64(stat.Ino)}
				if groups[key] == 0 {
					groups[key] = uint64(len(groups) + 1)
				}
				e.Inode = groups[key]
			}
		case info.Mode()&os.ModeSymlink != 0:
			e.Target, err = os.Readlink(path)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported file type: %s", name)
		}
		entries = append(entries, e)
		return nil
	})
	return entries, err
}

type archiveWriter struct {
	out    io.Writer
	length int64
}

func (w *archiveWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.length += int64(n)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func (w *archiveWriter) header(r record) error {
	const short, long = 0o777777, 0o77777777777
	dev, ino := r.object.id>>18, r.object.id&short
	nlink := r.nlink
	if nlink == 0 {
		nlink = uint32(r.object.links)
	}
	if dev > short || r.mode > short || r.uid > short || r.gid > short || nlink == 0 || nlink > short ||
		len(r.name) >= short || r.mtime < 0 || r.mtime > long || r.size < 0 || r.size > long {
		return fmt.Errorf("%s: value exceeds odc header limits", r.name)
	}
	_, err := fmt.Fprintf(w, "070707%06o%06o%06o%06o%06o%06o%06o%011o%06o%011o%s\x00",
		dev, ino, r.mode, r.uid, r.gid, nlink, 0, r.mtime, len(r.name)+1, r.size, r.name)
	return err
}

func (w *archiveWriter) file(open func(int) (io.ReadCloser, error), i int, size int64, buf []byte) error {
	f, err := open(i)
	if err != nil {
		return err
	}
	n, err := io.CopyBuffer(w, io.LimitReader(f, size+1), buf)
	if err == nil && n != size {
		err = fmt.Errorf("size changed while archiving: expected %d, read %d", size, n)
	}
	return errors.Join(err, f.Close())
}
