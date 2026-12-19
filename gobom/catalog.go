// SPDX-License-Identifier: MIT

package gobom

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

type catalogItem struct {
	parent  uint32
	name    string
	meta    BOMEntry
	aliasOf uint32   // path ID of the first name, or zero for a new object
	links   []string // full names on the first item of a hard-link group
}

// WriteFullBOM writes a BOM preserving the source tree's user and group IDs.
func WriteFullBOM(inputDir, outputPath string) error {
	return writeCatalogBOM(inputDir, outputPath, true)
}

// WritePackageBOM writes a BOM with zero user and group IDs without changing the source tree.
func WritePackageBOM(inputDir, outputPath string) error {
	return writeCatalogBOM(inputDir, outputPath, false)
}

func writeCatalogBOM(inputDir, outputPath string, keepOwners bool) error {
	items, err := scanCatalog(inputDir, keepOwners)
	if err != nil {
		return err
	}
	data, err := encodeBOM(items)
	if err != nil {
		return err
	}
	return os.WriteFile(outputPath, data, 0644)
}

// Entry describes one path for WriteEntries.
type Entry struct {
	// Path is "." for the first entry, then "./"-prefixed slash-separated
	// paths. A directory precedes its contents. A regular file's Checksum
	// is its POSIX cksum (see Cksum); a symlink's Size and Checksum are
	// derived from LinkName.
	BOMEntry
	// Inode groups the names of a hard-linked regular file: entries with the
	// same nonzero value share one metadata record. Zero means unlinked.
	Inode uint64
}

// WriteEntries writes a BOM for a tree described in memory, for callers
// that have already read every file once, for example to write a payload.
func WriteEntries(outputPath string, entries []Entry) error {
	items, err := catalog(entries)
	if err != nil {
		return err
	}
	data, err := encodeBOM(items)
	if err != nil {
		return err
	}
	return os.WriteFile(outputPath, data, 0644)
}

// Cksum computes the POSIX cksum that a BOM records for a regular file.
type Cksum struct {
	crc  catalogCRC
	size uint64
}

func (c *Cksum) Write(p []byte) (int, error) {
	c.crc.Write(p)
	c.size += uint64(len(p))
	return len(p), nil
}

// Sum32 returns the checksum of the bytes written so far.
func (c *Cksum) Sum32() uint32 { return c.crc.sum(c.size) }

// catalog orders entries breadth first with each sibling group sorted by
// name, which keeps parent IDs ascending as mkbom's readers expect.
func catalog(entries []Entry) ([]catalogItem, error) {
	if len(entries) == 0 || entries[0].Path != "." || entries[0].Type != TypeDir {
		return nil, fmt.Errorf("gobom: the first entry must be the directory \".\"")
	}
	children := make(map[string][]int)
	children["."] = nil
	for i, e := range entries[1:] {
		slash := strings.LastIndexByte(e.Path, '/')
		if len(e.Path) < 3 || e.Path[:2] != "./" || slash < 1 || slash == len(e.Path)-1 {
			return nil, fmt.Errorf("gobom: invalid path %q", e.Path)
		}
		parent := e.Path[:slash]
		siblings, ok := children[parent]
		if !ok {
			return nil, fmt.Errorf("gobom: %q precedes its parent directory", e.Path)
		}
		children[parent] = append(siblings, i+1)
		if e.Type == TypeDir {
			if _, dup := children[e.Path]; dup {
				return nil, fmt.Errorf("gobom: duplicate directory %q", e.Path)
			}
			children[e.Path] = nil
		}
	}

	items := []catalogItem{{name: ".", meta: entries[0].BOMEntry}}
	items[0].meta.Path = ""
	first := make(map[uint64]uint32)
	type directory struct {
		path string
		id   uint32
	}
	dirs := []directory{{".", 1}}
	for len(dirs) > 0 {
		dir := dirs[0]
		dirs = dirs[1:]
		group := children[dir.path]
		base := func(i int) string { return entries[i].Path[len(dir.path)+1:] }
		slices.SortFunc(group, func(a, b int) int { return strings.Compare(base(a), base(b)) })
		for _, i := range group {
			e := entries[i]
			item := catalogItem{parent: dir.id, name: base(i), meta: e.BOMEntry}
			item.meta.Path = ""
			switch e.Type {
			case TypeDir:
				dirs = append(dirs, directory{e.Path, uint32(len(items) + 1)})
			case TypeFile:
				if e.Sidecar {
					item.meta.Sidecar = true
					item.links = []string{e.Path}
					break
				}
				if e.Inode != 0 {
					if id := first[e.Inode]; id != 0 {
						original := &items[id-1]
						original.links = append(original.links, e.Path)
						item.aliasOf, item.meta = id, original.meta
						break
					}
					first[e.Inode] = uint32(len(items) + 1)
					item.links = []string{e.Path}
				}
			case TypeLink:
				item.meta.Size = uint64(len(e.LinkName))
				var crc Cksum
				crc.Write([]byte(e.LinkName))
				item.meta.Checksum = crc.Sum32()
			default:
				return nil, fmt.Errorf("gobom: %q has unsupported type %d", e.Path, e.Type)
			}
			items = append(items, item)
		}
	}
	for _, id := range first {
		slices.Sort(items[id-1].links)
	}
	return items, nil
}

func scanCatalog(root string, keepOwners bool) ([]catalogItem, error) {
	if root != "" {
		root = filepath.Clean(root) // Drop trailing slashes before checking for a symlink.
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected a directory", root)
	}

	type inode struct{ dev, ino uint64 }
	groups := make(map[inode]uint64)
	var entries []Entry
	buf := make([]byte, 32*1024)
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel != "." {
			rel = "./" + filepath.ToSlash(rel)
		}
		stat := info.Sys().(*syscall.Stat_t)
		e := Entry{BOMEntry: BOMEntry{Path: rel, Mode: uint16(stat.Mode), ModTime: uint32(info.ModTime().Unix())}}
		if keepOwners {
			e.UID, e.GID = stat.Uid, stat.Gid
		}
		switch {
		case info.IsDir():
			e.Type = TypeDir
		case info.Mode().IsRegular():
			e.Type = TypeFile
			e.Size = uint64(info.Size())
			if stat.Nlink > 1 {
				key := inode{uint64(stat.Dev), uint64(stat.Ino)}
				if groups[key] != 0 {
					// Every name shares the first name's metadata.
					e.Inode = groups[key]
					break
				}
				groups[key] = uint64(len(groups) + 1)
				e.Inode = groups[key]
			}
			e.Checksum, err = fileChecksum(path, e.Size, buf)
			if err != nil {
				return err
			}
		case info.Mode()&os.ModeSymlink != 0:
			e.Type = TypeLink
			e.LinkName, err = os.Readlink(path)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unsupported file type %s", path, info.Mode().Type())
		}
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return catalog(entries)
}

func fileChecksum(path string, size uint64, buf []byte) (uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	var crc catalogCRC
	// Read at most one extra byte to detect files that grew during the scan.
	limit := int64(min(size+1, math.MaxInt64))
	n, err := io.CopyBuffer(&crc, io.LimitReader(f, limit), buf)
	closeErr := f.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if uint64(n) != size {
		return 0, fmt.Errorf("%s: file size changed during scan", path)
	}
	return crc.sum(size), nil
}

// POSIX cksum processes the most significant bit first, starting with zero.
type catalogCRC uint32

var catalogCRCTable = func() [256]uint32 {
	var table [256]uint32
	for i := range table {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		table[i] = r
	}
	return table
}()

func (c *catalogCRC) Write(p []byte) (int, error) {
	r := uint32(*c)
	for _, b := range p {
		r = r<<8 ^ catalogCRCTable[byte(r>>24)^b]
	}
	*c = catalogCRC(r)
	return len(p), nil
}

func (c catalogCRC) sum(size uint64) uint32 {
	r := uint32(c)
	for ; size != 0; size >>= 8 {
		r = r<<8 ^ catalogCRCTable[byte(r>>24)^byte(size)]
	}
	return ^r
}
