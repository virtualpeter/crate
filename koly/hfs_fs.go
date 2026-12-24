package koly

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
)

func (v *hfsVolume) finish() error {
	v.resolveHardLinks()
	v.indexChildren()
	return v.loadAttrs()
}

func (v *hfsVolume) resolveHardLinks() {
	var fileDir, dirDir *hfsNode
	for _, n := range v.nodes {
		if n.parent != hfsRootID {
			continue
		}
		if strings.Contains(n.name, "HFS+ Private Data") && !strings.Contains(n.name, "Directory") {
			fileDir = n
		}
		if strings.Contains(n.name, "HFS+ Private Directory Data") {
			dirDir = n
		}
	}
	inodes := map[uint32]*hfsNode{}
	if fileDir != nil {
		for _, c := range v.scanChildren(fileDir.id) {
			var id uint32
			if _, err := fmt.Sscanf(c.name, "iNode%d", &id); err == nil {
				inodes[id] = c
			}
		}
	}
	dirs := map[uint32]*hfsNode{}
	if dirDir != nil {
		for _, c := range v.scanChildren(dirDir.id) {
			var id uint32
			if _, err := fmt.Sscanf(c.name, "dir_%d", &id); err == nil {
				dirs[id] = c
			}
		}
	}
	for _, n := range v.nodes {
		if n.linkID == 0 {
			continue
		}
		if n.dir {
			if target := dirs[n.linkID]; target != nil {
				n.id = target.id
			}
			continue
		}
		if target := inodes[n.linkID]; target != nil {
			n.data = target.data
			n.rsrc = target.rsrc
			n.size = target.size
			n.nlink = target.nlink
			if n.nlink < 2 {
				n.nlink = 2
			}
		}
	}
}

func (v *hfsVolume) scanChildren(parent uint32) []*hfsNode {
	var out []*hfsNode
	for _, n := range v.nodes {
		if n.parent == parent && n.id != parent {
			out = append(out, n)
		}
	}
	return out
}

func (v *hfsVolume) indexChildren() {
	v.kids = make(map[uint32][]*hfsNode, len(v.nodes))
	for _, n := range v.nodes {
		if n.parent == n.id {
			continue
		}
		v.kids[n.parent] = append(v.kids[n.parent], n)
	}
}

func (v *hfsVolume) children(parent uint32) []*hfsNode {
	if v.kids == nil {
		v.indexChildren()
	}
	return v.kids[parent]
}

func (v *hfsVolume) lookup(name string) (*hfsNode, error) {
	name = cleanVolPath(name)
	root := v.nodes[hfsRootID]
	if root == nil {
		// Root folder may be missing from the catalog walk if the thread
		// record is the only root entry. Synthesize it.
		root = &hfsNode{id: hfsRootID, dir: true, name: "/", mode: 0040755, nlink: 1}
		v.nodes[hfsRootID] = root
	}
	if name == "/" {
		return root, nil
	}
	cur := root
	for _, part := range strings.Split(strings.Trim(name, "/"), "/") {
		if part == "" || part == "." {
			continue
		}
		var next *hfsNode
		for _, c := range v.children(cur.id) {
			if c.name == part || (!v.caseSens && strings.EqualFold(c.name, part)) {
				next = c
				break
			}
		}
		if next == nil {
			return nil, fmt.Errorf("%s: not found", name)
		}
		cur = next
	}
	return cur, nil
}

func (v *hfsVolume) stat(n *hfsNode, volPath string) (Info, error) {
	unix := n.mode
	if n.symlink {
		unix = 0120000 | (unix & 0777)
		if unix&0777 == 0 {
			unix = 0120755
		}
	} else if n.dir {
		unix = 0040000 | (unix & 07777)
	} else if unix&0170000 == 0 {
		unix |= 0100000
	}
	size := n.size
	attrs, _ := v.xattrs(n)
	if raw, ok := attrs["com.apple.decmpfs"]; ok {
		if s, ok := decmpfsSize(raw); ok {
			size = s
		}
	}
	if n.symlink {
		if data, err := v.readRaw(n); err == nil {
			size = int64(len(data))
		}
	}
	link := uint64(n.id)
	if n.linkID != 0 {
		link = uint64(n.linkID)
	}
	return Info{
		Name:    path.Base(volPath),
		Path:    volPath,
		Size:    size,
		Mode:    modeFromUnix(unix),
		ModTime: n.mtime,
		LinkID:  link,
		Nlink:   n.nlink,
	}, nil
}

func (v *hfsVolume) readFile(name string) ([]byte, error) {
	n, err := v.lookup(name)
	if err != nil {
		return nil, err
	}
	if n.dir && !n.symlink {
		return nil, fmt.Errorf("%s: is a directory", name)
	}
	attrs, err := v.xattrs(n)
	if err != nil {
		return nil, err
	}
	if raw, ok := attrs["com.apple.decmpfs"]; ok {
		rsrc := attrs["com.apple.ResourceFork"]
		return decodeDecmpfs(raw, rsrc)
	}
	return v.readRaw(n)
}

func (v *hfsVolume) readRaw(n *hfsNode) ([]byte, error) {
	if n.data.size == 0 {
		return nil, nil
	}
	return v.readForkTyped(n.data, n.id, 0, 0, int64(n.data.size))
}

func (v *hfsVolume) loadAttrs() error {
	v.attrMap = map[uint32]map[string][]byte{}
	if v.attrs == nil {
		return nil
	}
	n := v.attrs.first
	for n != 0 {
		node, err := v.attrs.node(n)
		if err != nil {
			return err
		}
		for _, rec := range btreeRecords(node) {
			if len(rec) < 14 {
				continue
			}
			keyLen := int(binary.BigEndian.Uint16(rec[0:]))
			if 2+keyLen > len(rec) {
				continue
			}
			key := rec[:2+keyLen]
			data := rec[2+keyLen:]
			if len(data) < 16 {
				continue
			}
			fileID := binary.BigEndian.Uint32(key[4:])
			name := attrName(key)
			kind := binary.BigEndian.Uint32(data[0:])
			var val []byte
			switch kind {
			case attrInline:
				size := int(binary.BigEndian.Uint32(data[12:]))
				if 16+size <= len(data) {
					val = append([]byte(nil), data[16:16+size]...)
				}
			case attrFork, attrExtent:
				if len(data) < 16+80 {
					continue
				}
				f := readFork(data[16:])
				if f.size > 0 {
					val, _ = v.readForkTyped(f, fileID, 0, 0, int64(f.size))
				}
			}
			if v.attrMap[fileID] == nil {
				v.attrMap[fileID] = map[string][]byte{}
			}
			v.attrMap[fileID][name] = val
		}
		n = binary.BigEndian.Uint32(node[0:])
	}
	return nil
}

func (v *hfsVolume) xattrs(n *hfsNode) (map[string][]byte, error) {
	out := map[string][]byte{}
	for k, val := range v.attrMap[n.id] {
		out[k] = val
	}
	if n.rsrc.size > 0 {
		if _, ok := out["com.apple.ResourceFork"]; !ok {
			rsrc, err := v.readForkTyped(n.rsrc, n.id, 0xff, 0, int64(n.rsrc.size))
			if err != nil {
				return nil, err
			}
			out["com.apple.ResourceFork"] = rsrc
		}
	}
	if finderNonZero(n.finder) {
		if _, ok := out["com.apple.FinderInfo"]; !ok {
			out["com.apple.FinderInfo"] = append([]byte(nil), n.finder...)
		}
	}
	return out, nil
}

func finderNonZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return true
		}
	}
	return false
}
