package koly

import (
	"encoding/binary"
	"fmt"
	"path"
)

func (v *apfsVolume) finish() error {
	for id, attrs := range v.xattrs {
		for name, raw := range attrs {
			if len(raw) >= 12 && binary.LittleEndian.Uint16(raw[0:])&xattrStream != 0 && binary.LittleEndian.Uint16(raw[0:])&xattrEmbedded == 0 {
				xid := binary.LittleEndian.Uint64(raw[4:])
				size := int64(0)
				if len(raw) >= 20 {
					size = int64(binary.LittleEndian.Uint64(raw[12:]))
				}
				data, err := v.readStream(xid, size)
				if err != nil {
					return fmt.Errorf("xattr %s on %d: %w", name, id, err)
				}
				attrs[name] = data
			}
		}
	}
	return nil
}

func (v *apfsVolume) stat(id uint64, volPath, name string) (Info, error) {
	ino := v.inodes[id]
	if ino == nil {
		return Info{}, fmt.Errorf("%s: missing inode %d", volPath, id)
	}
	unix := ino.mode
	if unix&0170000 == 0 {
		unix |= 0100000
	}
	size := ino.size
	attrs := v.xattrs[id]
	if raw, ok := attrs["com.apple.decmpfs"]; ok {
		if s, ok := decmpfsSize(raw); ok {
			size = s
		}
	}
	if unix&0170000 == 0120000 && size == 0 {
		if data, err := v.readInode(ino); err == nil {
			size = int64(len(data))
		}
	}
	nlink := ino.nlink
	if nlink == 0 {
		nlink = 1
	}
	if name == "" {
		name = path.Base(volPath)
	}
	return Info{
		Name:    name,
		Path:    volPath,
		Size:    size,
		Mode:    modeFromUnix(unix),
		ModTime: ino.mtime,
		LinkID:  id,
		Nlink:   nlink,
	}, nil
}

func (v *apfsVolume) readFile(name string) ([]byte, error) {
	ino, _, err := v.lookupPath(name)
	if err != nil {
		return nil, err
	}
	if ino.mode&0170000 == 0040000 {
		return nil, fmt.Errorf("%s: is a directory", name)
	}
	attrs := v.xattrs[ino.id]
	if raw, ok := attrs["com.apple.decmpfs"]; ok {
		return decodeDecmpfs(raw, attrs["com.apple.ResourceFork"])
	}
	return v.readInode(ino)
}

func (v *apfsVolume) readInode(ino *apfsInode) ([]byte, error) {
	id := ino.private
	if id == 0 {
		id = ino.id
	}
	size := ino.size
	if size == 0 {
		// Fall back to extent lengths.
		for _, e := range v.extents[id] {
			if end := int64(e.logical + e.length); end > size {
				size = end
			}
		}
	}
	return v.readStream(id, size)
}

func (v *apfsVolume) listXattrs(id uint64) map[string][]byte {
	out := map[string][]byte{}
	for k, val := range v.xattrs[id] {
		out[k] = val
	}
	if ino := v.inodes[id]; ino != nil && finderNonZero(ino.finder) {
		if _, ok := out["com.apple.FinderInfo"]; !ok {
			out["com.apple.FinderInfo"] = append([]byte(nil), ino.finder...)
		}
	}
	return out
}
