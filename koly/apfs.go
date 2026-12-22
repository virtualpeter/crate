package koly

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

const (
	nxMagic     = 0x4253584e // BSXN
	apfsMagic   = 0x42535041 // BSPA
	objTypeMask = 0xffff
	objPhysical = 0x40000000
	objEphem    = 0x80000000

	apfsTypeInode      = 3
	apfsTypeXattr      = 4
	apfsTypeSibling    = 5
	apfsTypeDstream    = 6
	apfsTypeFileExt    = 8
	apfsTypeDirRec     = 9
	apfsTypeSiblingMap = 12

	rootDirIno = 2

	xattrEmbedded = 0x0002
	xattrStream   = 0x0001

	inoExtDstream = 8
	inoExtFinder  = 7
	drecSibling   = 1
)

type apfsContainer struct {
	img       *Image
	base      int64
	blockSize uint32
	xid       uint64
	omap      *apfsOmap
	fsOids    []uint64
}

type apfsOmap struct {
	c    *apfsContainer
	tree *apfsTree
}

type apfsTree struct {
	c        *apfsContainer
	root     uint64
	phys     bool
	nodeSize uint32
}

type apfsVolume struct {
	c        *apfsContainer
	name     string
	omap     *apfsOmap
	tree     *apfsTree
	hashed   bool
	inodes   map[uint64]*apfsInode
	children map[uint64][]apfsDirent
	extents  map[uint64][]apfsExtent
	xattrs   map[uint64]map[string][]byte
}

type apfsInode struct {
	id, parent, private uint64
	mode                uint32
	nlink               uint32
	mtime               time.Time
	size                int64
	flags               uint32
	finder              []byte
}

type apfsDirent struct {
	name string
	id   uint64
	mode uint16
}

type apfsExtent struct {
	logical, length, phys uint64
}

func openAPFS(img *Image, base int64) (*apfsContainer, error) {
	sb, err := img.ReadFull(base, 4096)
	if err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(sb[32:]) != nxMagic {
		return nil, fmt.Errorf("not an APFS container")
	}
	c := &apfsContainer{
		img:       img,
		base:      base,
		blockSize: binary.LittleEndian.Uint32(sb[36:]),
	}
	if c.blockSize == 0 {
		c.blockSize = 4096
	}
	best, err := c.latestSuper(sb)
	if err != nil {
		return nil, err
	}
	c.xid = binary.LittleEndian.Uint64(best[16:])
	omapOid := binary.LittleEndian.Uint64(best[160:])
	for i := 0; i < 100; i++ {
		oid := binary.LittleEndian.Uint64(best[184+i*8:])
		if oid != 0 {
			c.fsOids = append(c.fsOids, oid)
		}
	}
	omapBlock, err := c.readBlock(omapOid)
	if err != nil {
		return nil, err
	}
	treeOid := binary.LittleEndian.Uint64(omapBlock[48:])
	c.omap = &apfsOmap{c: c, tree: &apfsTree{c: c, root: treeOid, phys: true, nodeSize: c.blockSize}}
	return c, nil
}

func (c *apfsContainer) latestSuper(block0 []byte) ([]byte, error) {
	xpDescBlocks := binary.LittleEndian.Uint32(block0[104:])
	xpDescBase := int64(binary.LittleEndian.Uint64(block0[112:]))
	best := block0
	bestXid := binary.LittleEndian.Uint64(block0[16:])
	for i := uint32(0); i < xpDescBlocks; i++ {
		b, err := c.readBlock(uint64(xpDescBase + int64(i)))
		if err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(b[32:]) != nxMagic {
			continue
		}
		xid := binary.LittleEndian.Uint64(b[16:])
		if xid >= bestXid {
			best, bestXid = b, xid
		}
	}
	return best, nil
}

func (c *apfsContainer) readBlock(paddr uint64) ([]byte, error) {
	return c.img.ReadFull(c.base+int64(paddr)*int64(c.blockSize), int(c.blockSize))
}

func (o *apfsOmap) lookup(oid, xid uint64) (uint64, error) {
	var found uint64
	var foundXid uint64
	err := o.tree.walk(func(key, val []byte) error {
		if len(key) < 16 || len(val) < 16 {
			return nil
		}
		koid := binary.LittleEndian.Uint64(key[0:])
		kxid := binary.LittleEndian.Uint64(key[8:])
		if koid != oid || kxid > xid {
			return nil
		}
		if kxid >= foundXid {
			foundXid = kxid
			found = binary.LittleEndian.Uint64(val[8:])
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if found == 0 {
		return 0, fmt.Errorf("APFS object %d not in object map", oid)
	}
	return found, nil
}

func (t *apfsTree) readNode(oid uint64, xid uint64) ([]byte, error) {
	paddr := oid
	if !t.phys {
		var err error
		paddr, err = t.c.omap.lookup(oid, xid)
		if err != nil {
			return nil, err
		}
	}
	return t.c.readBlock(paddr)
}

func (t *apfsTree) walk(fn func(key, val []byte) error) error {
	return t.walkNode(t.root, t.c.xid, fn)
}

func (t *apfsTree) walkNode(oid, xid uint64, fn func(key, val []byte) error) error {
	node, err := t.readNode(oid, xid)
	if err != nil {
		return err
	}
	flags := binary.LittleEndian.Uint16(node[32:])
	level := binary.LittleEndian.Uint16(node[34:])
	nkeys := binary.LittleEndian.Uint32(node[36:])
	tocOff := binary.LittleEndian.Uint16(node[40:])
	tocLen := binary.LittleEndian.Uint16(node[42:])
	data := node[56:]
	toc := data[tocOff : tocOff+tocLen]
	keyBase := int(tocOff + tocLen)
	valEnd := len(data)
	if flags&1 != 0 { // root
		valEnd -= 40 // btree_info
	}
	fixed := flags&4 != 0
	for i := uint32(0); i < nkeys; i++ {
		var key, val []byte
		if fixed {
			koff := binary.LittleEndian.Uint16(toc[i*4:])
			voff := binary.LittleEndian.Uint16(toc[i*4+2:])
			key = data[keyBase+int(koff):]
			val = data[valEnd-int(voff):]
		} else {
			koff := binary.LittleEndian.Uint16(toc[i*8:])
			klen := binary.LittleEndian.Uint16(toc[i*8+2:])
			voff := binary.LittleEndian.Uint16(toc[i*8+4:])
			vlen := binary.LittleEndian.Uint16(toc[i*8+6:])
			key = data[keyBase+int(koff) : keyBase+int(koff)+int(klen)]
			val = data[valEnd-int(voff) : valEnd-int(voff)+int(vlen)]
		}
		if level > 0 {
			child := binary.LittleEndian.Uint64(val)
			if err := t.walkNode(child, xid, fn); err != nil {
				return err
			}
			continue
		}
		if err := fn(key, val); err != nil {
			return err
		}
	}
	return nil
}

func (c *apfsContainer) volumes() ([]*apfsVolume, error) {
	var out []*apfsVolume
	for _, oid := range c.fsOids {
		paddr, err := c.omap.lookup(oid, c.xid)
		if err != nil {
			return nil, err
		}
		sb, err := c.readBlock(paddr)
		if err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(sb[32:]) != apfsMagic {
			continue
		}
		vol, err := c.openVolume(sb)
		if err != nil {
			return nil, err
		}
		out = append(out, vol)
	}
	return out, nil
}

func (c *apfsContainer) openVolume(sb []byte) (*apfsVolume, error) {
	incompat := binary.LittleEndian.Uint64(sb[56:])
	omapOid := binary.LittleEndian.Uint64(sb[128:])
	rootOid := binary.LittleEndian.Uint64(sb[136:])
	name := cstring(sb[704:960])
	// Volume object maps are physical objects, unlike volume superblocks.
	omapBlock, err := c.readBlock(omapOid)
	if err != nil {
		return nil, err
	}
	treeOid := binary.LittleEndian.Uint64(omapBlock[48:])
	v := &apfsVolume{
		c:        c,
		name:     name,
		omap:     &apfsOmap{c: c, tree: &apfsTree{c: c, root: treeOid, phys: true, nodeSize: c.blockSize}},
		tree:     &apfsTree{c: c, root: rootOid, phys: false, nodeSize: c.blockSize},
		hashed:   incompat&1 != 0,
		inodes:   map[uint64]*apfsInode{},
		children: map[uint64][]apfsDirent{},
		extents:  map[uint64][]apfsExtent{},
		xattrs:   map[uint64]map[string][]byte{},
	}
	// Volume object maps use the volume omap, not the container omap.
	v.tree.c = c
	if err := v.load(); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *apfsVolume) lookupOID(oid uint64) (uint64, error) {
	return v.omap.lookup(oid, v.c.xid)
}

func (t *apfsTree) walkVol(v *apfsVolume, fn func(key, val []byte) error) error {
	return t.walkVolNode(v, t.root, fn)
}

func (t *apfsTree) walkVolNode(v *apfsVolume, oid uint64, fn func(key, val []byte) error) error {
	paddr, err := v.lookupOID(oid)
	if err != nil {
		return err
	}
	node, err := v.c.readBlock(paddr)
	if err != nil {
		return err
	}
	flags := binary.LittleEndian.Uint16(node[32:])
	level := binary.LittleEndian.Uint16(node[34:])
	nkeys := binary.LittleEndian.Uint32(node[36:])
	tocOff := binary.LittleEndian.Uint16(node[40:])
	tocLen := binary.LittleEndian.Uint16(node[42:])
	data := node[56:]
	if int(tocOff+tocLen) > len(data) {
		return fmt.Errorf("APFS btree TOC overruns node")
	}
	toc := data[tocOff : tocOff+tocLen]
	keyBase := int(tocOff + tocLen)
	valEnd := len(data)
	if flags&1 != 0 {
		valEnd -= 40
	}
	fixed := flags&4 != 0
	for i := uint32(0); i < nkeys; i++ {
		var key, val []byte
		if fixed {
			if int(i*4+4) > len(toc) {
				return fmt.Errorf("APFS fixed TOC overrun")
			}
			koff := binary.LittleEndian.Uint16(toc[i*4:])
			voff := binary.LittleEndian.Uint16(toc[i*4+2:])
			key = data[keyBase+int(koff):]
			if int(voff) > valEnd {
				return fmt.Errorf("APFS value offset")
			}
			val = data[valEnd-int(voff):]
		} else {
			if int(i*8+8) > len(toc) {
				return fmt.Errorf("APFS TOC overrun")
			}
			koff := binary.LittleEndian.Uint16(toc[i*8:])
			klen := binary.LittleEndian.Uint16(toc[i*8+2:])
			voff := binary.LittleEndian.Uint16(toc[i*8+4:])
			vlen := binary.LittleEndian.Uint16(toc[i*8+6:])
			ks := keyBase + int(koff)
			if ks+int(klen) > len(data) || int(voff) > valEnd || valEnd-int(voff)+int(vlen) > len(data) {
				return fmt.Errorf("APFS key/value overrun")
			}
			key = data[ks : ks+int(klen)]
			val = data[valEnd-int(voff) : valEnd-int(voff)+int(vlen)]
		}
		if level > 0 {
			if len(val) < 8 {
				return fmt.Errorf("APFS index value too short")
			}
			child := binary.LittleEndian.Uint64(val)
			if err := t.walkVolNode(v, child, fn); err != nil {
				return err
			}
			continue
		}
		if err := fn(key, val); err != nil {
			return err
		}
	}
	return nil
}

func (v *apfsVolume) load() error {
	return v.tree.walkVol(v, func(key, val []byte) error {
		if len(key) < 8 {
			return nil
		}
		hdr := binary.LittleEndian.Uint64(key[0:])
		id := hdr & 0x0fffffffffffffff
		typ := (hdr >> 60) & 0xf
		switch typ {
		case apfsTypeInode:
			if len(val) < 92 {
				return nil
			}
			ino := &apfsInode{
				id:      id,
				parent:  binary.LittleEndian.Uint64(val[0:]),
				private: binary.LittleEndian.Uint64(val[8:]),
				mtime:   time.Unix(0, int64(binary.LittleEndian.Uint64(val[24:]))),
				flags:   binary.LittleEndian.Uint32(val[68:]),
				mode:    uint32(binary.LittleEndian.Uint16(val[80:])),
			}
			nlink := binary.LittleEndian.Uint32(val[60:])
			ino.nlink = nlink
			if len(val) > 92 {
				parseInodeXfields(val[92:], ino)
			}
			v.inodes[id] = ino
		case apfsTypeDirRec:
			name, err := drecName(key, v.hashed)
			if err != nil {
				return nil
			}
			if len(val) < 18 {
				return nil
			}
			v.children[id] = append(v.children[id], apfsDirent{
				name: name,
				id:   binary.LittleEndian.Uint64(val[0:]),
				mode: binary.LittleEndian.Uint16(val[16:]),
			})
		case apfsTypeFileExt:
			if len(key) < 16 || len(val) < 24 {
				return nil
			}
			logical := binary.LittleEndian.Uint64(key[8:])
			length := binary.LittleEndian.Uint64(val[0:]) & 0x00ffffffffffffff
			phys := binary.LittleEndian.Uint64(val[8:])
			v.extents[id] = append(v.extents[id], apfsExtent{logical, length, phys})
		case apfsTypeXattr:
			name := xattrName(key)
			if name == "" || len(val) < 4 {
				return nil
			}
			flags := binary.LittleEndian.Uint16(val[0:])
			xlen := binary.LittleEndian.Uint16(val[2:])
			var data []byte
			if flags&xattrEmbedded != 0 && 4+int(xlen) <= len(val) {
				data = append([]byte(nil), val[4:4+xlen]...)
			} else if flags&xattrStream != 0 && len(val) >= 12 {
				// Stream bytes are resolved after extents are loaded.
				data = append([]byte(nil), val...)
			}
			if v.xattrs[id] == nil {
				v.xattrs[id] = map[string][]byte{}
			}
			v.xattrs[id][name] = data
		}
		return nil
	})
}

func drecName(key []byte, hashed bool) (string, error) {
	if hashed {
		if len(key) < 12 {
			return "", fmt.Errorf("short hashed drec")
		}
		n := int(binary.LittleEndian.Uint32(key[8:]) & 0x3ff)
		if 12+n > len(key) {
			return "", fmt.Errorf("hashed drec name overrun")
		}
		name := key[12 : 12+n]
		if len(name) > 0 && name[len(name)-1] == 0 {
			name = name[:len(name)-1]
		}
		return string(name), nil
	}
	if len(key) < 10 {
		return "", fmt.Errorf("short drec")
	}
	n := int(binary.LittleEndian.Uint16(key[8:]))
	if 10+n > len(key) {
		return "", fmt.Errorf("drec name overrun")
	}
	name := key[10 : 10+n]
	if len(name) > 0 && name[len(name)-1] == 0 {
		name = name[:len(name)-1]
	}
	return string(name), nil
}

func xattrName(key []byte) string {
	if len(key) < 10 {
		return ""
	}
	n := int(binary.LittleEndian.Uint16(key[8:]))
	if 10+n > len(key) {
		return ""
	}
	name := key[10 : 10+n]
	if len(name) > 0 && name[len(name)-1] == 0 {
		name = name[:len(name)-1]
	}
	return string(name)
}

func parseInodeXfields(b []byte, ino *apfsInode) {
	if len(b) < 4 {
		return
	}
	n := int(binary.LittleEndian.Uint16(b[0:]))
	p := 4
	type xf struct {
		typ  byte
		size int
	}
	fields := make([]xf, 0, n)
	for i := 0; i < n && p+4 <= len(b); i++ {
		fields = append(fields, xf{
			typ:  b[p],
			size: int(binary.LittleEndian.Uint16(b[p+2:])),
		})
		p += 4
	}
	for _, f := range fields {
		if f.size < 0 || p+f.size > len(b) {
			return
		}
		switch f.typ {
		case inoExtDstream:
			if f.size >= 8 {
				ino.size = int64(binary.LittleEndian.Uint64(b[p:]))
			}
		case inoExtFinder:
			ino.finder = append([]byte(nil), b[p:p+f.size]...)
		}
		p += (f.size + 7) &^ 7
	}
}

func (v *apfsVolume) readStream(id uint64, size int64) ([]byte, error) {
	if size < 0 || size > 1<<30 {
		return nil, fmt.Errorf("APFS stream %d has invalid size %d", id, size)
	}
	exts := v.extents[id]
	out := make([]byte, size)
	for _, e := range exts {
		if e.phys == 0 {
			continue
		}
		n := int64(e.length)
		if e.logical+uint64(n) > uint64(size) {
			n = size - int64(e.logical)
		}
		if n <= 0 {
			continue
		}
		b, err := v.c.img.ReadFull(v.c.base+int64(e.phys)*int64(v.c.blockSize), int(n))
		if err != nil {
			return nil, err
		}
		copy(out[e.logical:], b)
	}
	return out, nil
}

func (v *apfsVolume) lookupPath(path string) (*apfsInode, string, error) {
	path = strings.Trim(path, "/")
	ino := v.inodes[rootDirIno]
	if ino == nil {
		return nil, "", fmt.Errorf("APFS volume has no root inode")
	}
	if path == "" {
		return ino, "/", nil
	}
	cur := ino
	var name string
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." {
			continue
		}
		found := false
		for _, e := range v.children[cur.id] {
			if e.name == part {
				next := v.inodes[e.id]
				if next == nil {
					return nil, "", fmt.Errorf("%s: missing inode %d", part, e.id)
				}
				cur = next
				name = part
				found = true
				break
			}
		}
		if !found {
			return nil, "", fmt.Errorf("%s: not found", path)
		}
	}
	return cur, name, nil
}
