package koly

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	hfsPlusSig = 0x482b
	hfsxSig    = 0x4858
	hfsSig     = 0x4244

	hfsRootID = 2

	catFolder  = 1
	catFile    = 2
	catFThread = 3
	catDThread = 4

	attrInline = 0x10
	attrFork   = 0x20
	attrExtent = 0x30

	hfsEpoch = 2082844800 // seconds between 1904 and 1970
)

type hfsVolume struct {
	img       *Image
	base      int64
	blockSize uint32
	caseSens  bool
	catalog   *btree
	extents   *btree
	attrs     *btree
	nodes     map[uint32]*hfsNode
	kids      map[uint32][]*hfsNode
	attrMap   map[uint32]map[string][]byte
}

type hfsNode struct {
	id      uint32
	parent  uint32
	name    string
	dir     bool
	mode    uint32
	mtime   time.Time
	size    int64
	nlink   uint32
	linkID  uint32
	data    fork
	rsrc    fork
	finder  []byte
	symlink bool
}

type fork struct {
	size    uint64
	blocks  uint32
	extents [8]extent
}

type extent struct {
	start, count uint32
}

type btree struct {
	vol      *hfsVolume
	fork     fork
	nodeSize uint16
	root     uint32
	first    uint32
	fileID   uint32
	keyCmp   func(a, b []byte) int
}

func openHFS(img *Image, base int64) (*hfsVolume, error) {
	hdr, err := img.ReadFull(base+1024, 512)
	if err != nil {
		return nil, err
	}
	sig := binary.BigEndian.Uint16(hdr[0:])
	if sig == hfsSig {
		embedSig := binary.BigEndian.Uint16(hdr[0x7c:])
		if embedSig != hfsPlusSig && embedSig != hfsxSig {
			return nil, fmt.Errorf("HFS wrapper without HFS+")
		}
		alBlkSize := binary.BigEndian.Uint32(hdr[0x14:])
		startBlock := binary.BigEndian.Uint16(hdr[0x1c:])
		embedStart := binary.BigEndian.Uint16(hdr[0x7e:])
		base = base + int64(startBlock)*512 + int64(embedStart)*int64(alBlkSize)
		hdr, err = img.ReadFull(base+1024, 512)
		if err != nil {
			return nil, err
		}
		sig = binary.BigEndian.Uint16(hdr[0:])
	}
	if sig != hfsPlusSig && sig != hfsxSig {
		return nil, fmt.Errorf("not an HFS+ volume")
	}
	v := &hfsVolume{
		img:       img,
		base:      base,
		blockSize: binary.BigEndian.Uint32(hdr[40:]),
		nodes:     map[uint32]*hfsNode{},
	}
	if v.blockSize == 0 {
		return nil, fmt.Errorf("HFS+ block size is zero")
	}
	if sig == hfsxSig {
		// keyCompareType at offset 8 of the catalog header tells case sensitivity.
	}
	extFork := readFork(hdr[192:])
	catFork := readFork(hdr[272:])
	attrFork := readFork(hdr[352:])
	v.extents, err = openBTree(v, extFork, 3, compareExtentKeys)
	if err != nil {
		return nil, fmt.Errorf("HFS+ extents: %w", err)
	}
	v.catalog, err = openBTree(v, catFork, 4, v.compareCatalogKeys)
	if err != nil {
		return nil, fmt.Errorf("HFS+ catalog: %w", err)
	}
	if attrFork.blocks > 0 {
		v.attrs, err = openBTree(v, attrFork, 8, compareAttrKeys)
		if err != nil {
			return nil, fmt.Errorf("HFS+ attributes: %w", err)
		}
	}
	if sig == hfsxSig {
		hdrNode, err := v.catalog.node(0)
		if err == nil && len(hdrNode) > 14+8 {
			// BTHeaderRec keyCompareType is at header record offset 0x2e?
			// After BTNodeDescriptor (14) + header: treeDepth(2)+root(4)+leafRecords(4)+firstLeaf(4)+lastLeaf(4)+nodeSize(2)+maxKey(2)+totalNodes(4)+freeNodes(4)+reserved(2)+clump(4)+btreeType(1)+keyCompareType(1)
			rec := catalogHeader(hdrNode)
			if len(rec) > 0x25 && rec[0x25] == 0xbc {
				v.caseSens = true
			}
		}
	}
	if err := v.loadCatalog(); err != nil {
		return nil, err
	}
	return v, nil
}

func catalogHeader(node []byte) []byte {
	recs := btreeRecords(node)
	if len(recs) == 0 {
		return nil
	}
	return recs[0]
}

func readFork(b []byte) fork {
	var f fork
	if len(b) < 80 {
		return f
	}
	f.size = binary.BigEndian.Uint64(b[0:])
	f.blocks = binary.BigEndian.Uint32(b[12:])
	for i := 0; i < 8; i++ {
		f.extents[i] = extent{
			start: binary.BigEndian.Uint32(b[16+i*8:]),
			count: binary.BigEndian.Uint32(b[20+i*8:]),
		}
	}
	return f
}

func openBTree(v *hfsVolume, f fork, fileID uint32, cmp func(a, b []byte) int) (*btree, error) {
	t := &btree{vol: v, fork: f, fileID: fileID, keyCmp: cmp}
	// Node 0 is the header; node size is in the header record.
	raw, err := v.readForkID(f, fileID, 0, 512)
	if err != nil {
		return nil, err
	}
	if len(raw) < 14+20 {
		return nil, fmt.Errorf("short btree header")
	}
	// The header record always starts at offset 14, so the node size is
	// readable before the node length is known.
	t.nodeSize = binary.BigEndian.Uint16(raw[14+18:])
	if t.nodeSize < 512 {
		return nil, fmt.Errorf("bad btree node size %d", t.nodeSize)
	}
	raw, err = t.node(0)
	if err != nil {
		return nil, err
	}
	recs := btreeRecords(raw)
	if len(recs) == 0 {
		return nil, fmt.Errorf("btree header has no records")
	}
	h := recs[0]
	t.root = binary.BigEndian.Uint32(h[2:])
	t.first = binary.BigEndian.Uint32(h[10:])
	return t, nil
}

func (v *hfsVolume) readFork(f fork, off, n int64) ([]byte, error) {
	return v.readForkID(f, 0, off, n)
}

func (v *hfsVolume) readForkTyped(f fork, fileID uint32, forkType uint8, off, n int64) ([]byte, error) {
	return v.readForkIDType(f, fileID, forkType, off, n)
}

func (v *hfsVolume) readForkID(f fork, fileID uint32, off, n int64) ([]byte, error) {
	return v.readForkIDType(f, fileID, 0, off, n)
}

func (v *hfsVolume) readForkIDType(f fork, fileID uint32, forkType uint8, off, n int64) ([]byte, error) {
	if off >= int64(f.size) {
		return nil, io.EOF
	}
	if off+n > int64(f.size) {
		n = int64(f.size) - off
	}
	out := make([]byte, n)
	done := int64(0)
	extents, err := v.forkExtents(f, fileID, forkType)
	if err != nil {
		return nil, err
	}
	var logical int64
	for _, e := range extents {
		extBytes := int64(e.count) * int64(v.blockSize)
		if logical+extBytes <= off {
			logical += extBytes
			continue
		}
		start := off - logical
		if start < 0 {
			start = 0
		}
		phys := v.base + int64(e.start)*int64(v.blockSize) + start
		want := extBytes - start
		if want > n-done {
			want = n - done
		}
		b, err := v.img.ReadFull(phys, int(want))
		if err != nil {
			return nil, err
		}
		copy(out[done:], b)
		done += want
		logical += extBytes
		if done >= n {
			break
		}
	}
	return out[:done], nil
}

func (v *hfsVolume) forkExtents(f fork, fileID uint32, forkType uint8) ([]extent, error) {
	var out []extent
	var blocks uint32
	for _, e := range f.extents {
		if e.count == 0 {
			break
		}
		out = append(out, e)
		blocks += e.count
	}
	for blocks < f.blocks && v.extents != nil && fileID != 0 {
		more, err := v.overflowExtents(fileID, forkType, blocks)
		if err != nil || len(more) == 0 {
			break
		}
		out = append(out, more...)
		for _, e := range more {
			blocks += e.count
		}
	}
	return out, nil
}

func (t *btree) node(n uint32) ([]byte, error) {
	return t.vol.readForkID(t.fork, t.fileID, int64(n)*int64(t.nodeSize), int64(t.nodeSize))
}

func btreeRecords(node []byte) [][]byte {
	if len(node) < 14 {
		return nil
	}
	n := int(binary.BigEndian.Uint16(node[10:]))
	out := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		off := int(binary.BigEndian.Uint16(node[len(node)-2*(i+1):]))
		next := len(node) - 2*(n+1)
		if i+1 < n {
			next = int(binary.BigEndian.Uint16(node[len(node)-2*(i+2):]))
		} else {
			next = int(binary.BigEndian.Uint16(node[len(node)-2*(n+1):]))
		}
		if off < 0 || next > len(node) || off > next {
			continue
		}
		out = append(out, node[off:next])
	}
	return out
}

func (v *hfsVolume) loadCatalog() error {
	n := v.catalog.first
	for n != 0 {
		node, err := v.catalog.node(n)
		if err != nil {
			return err
		}
		for _, rec := range btreeRecords(node) {
			if len(rec) < 8 {
				continue
			}
			keyLen := int(binary.BigEndian.Uint16(rec[0:]))
			if 2+keyLen > len(rec) {
				continue
			}
			key := rec[:2+keyLen]
			data := rec[2+keyLen:]
			if len(data) < 2 {
				continue
			}
			parent := binary.BigEndian.Uint32(key[2:])
			name := catalogName(key)
			kind := binary.BigEndian.Uint16(data[0:])
			switch kind {
			case catFolder:
				if len(data) < 88 {
					continue
				}
				id := binary.BigEndian.Uint32(data[8:])
				mode := uint32(binary.BigEndian.Uint16(data[42:]))
				if mode == 0 {
					mode = 0040755
				}
				v.nodes[id] = &hfsNode{
					id: id, parent: parent, name: name, dir: true,
					mode:   mode,
					mtime:  hfsTime(binary.BigEndian.Uint32(data[16:])),
					nlink:  1,
					linkID: binary.BigEndian.Uint32(data[44:]),
					finder: append([]byte(nil), data[48:80]...),
				}
			case catFile:
				if len(data) < 248 {
					continue
				}
				id := binary.BigEndian.Uint32(data[8:])
				mode := uint32(binary.BigEndian.Uint16(data[42:]))
				if mode == 0 {
					mode = 0100644
				}
				node := &hfsNode{
					id: id, parent: parent, name: name,
					mode:   mode,
					mtime:  hfsTime(binary.BigEndian.Uint32(data[16:])),
					nlink:  1,
					data:   readFork(data[88:]),
					rsrc:   readFork(data[168:]),
					finder: append([]byte(nil), data[48:80]...),
				}
				node.size = int64(node.data.size)
				fdType := binary.BigEndian.Uint32(data[48:])
				if fdType == 0x736c6e6b { // slnk
					node.symlink = true
				}
				if fdType == 0x686c6e6b { // hlnk
					node.linkID = binary.BigEndian.Uint32(data[44:])
				}
				v.nodes[id] = node
			}
		}
		n = binary.BigEndian.Uint32(node[0:])
	}
	return nil
}

func catalogName(key []byte) string {
	if len(key) < 8 {
		return ""
	}
	n := int(binary.BigEndian.Uint16(key[6:]))
	if 8+n*2 > len(key) {
		n = (len(key) - 8) / 2
	}
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = binary.BigEndian.Uint16(key[8+i*2:])
	}
	return string(utf16.Decode(u))
}

func (v *hfsVolume) compareCatalogKeys(a, b []byte) int {
	if len(a) < 6 || len(b) < 6 {
		return 0
	}
	pa := binary.BigEndian.Uint32(a[2:])
	pb := binary.BigEndian.Uint32(b[2:])
	if pa != pb {
		if pa < pb {
			return -1
		}
		return 1
	}
	return strings.Compare(catalogName(a), catalogName(b))
}

func compareExtentKeys(a, b []byte) int {
	if len(a) < 12 || len(b) < 12 {
		return 0
	}
	if a[2] != b[2] {
		if a[2] < b[2] {
			return -1
		}
		return 1
	}
	ida, idb := binary.BigEndian.Uint32(a[4:]), binary.BigEndian.Uint32(b[4:])
	if ida != idb {
		if ida < idb {
			return -1
		}
		return 1
	}
	sa, sb := binary.BigEndian.Uint32(a[8:]), binary.BigEndian.Uint32(b[8:])
	if sa < sb {
		return -1
	}
	if sa > sb {
		return 1
	}
	return 0
}

func compareAttrKeys(a, b []byte) int {
	if len(a) < 14 || len(b) < 14 {
		return 0
	}
	ida, idb := binary.BigEndian.Uint32(a[4:]), binary.BigEndian.Uint32(b[4:])
	if ida != idb {
		if ida < idb {
			return -1
		}
		return 1
	}
	return strings.Compare(attrName(a), attrName(b))
}

func attrName(key []byte) string {
	if len(key) < 14 {
		return ""
	}
	n := int(binary.BigEndian.Uint16(key[12:]))
	u := make([]uint16, 0, n)
	for i := 0; i < n && 14+i*2+1 < len(key); i++ {
		u = append(u, binary.BigEndian.Uint16(key[14+i*2:]))
	}
	return string(utf16.Decode(u))
}

func hfsTime(sec uint32) time.Time {
	if sec < hfsEpoch {
		return time.Unix(0, 0)
	}
	return time.Unix(int64(sec-hfsEpoch), 0)
}

func (v *hfsVolume) overflowExtents(fileID uint32, forkType uint8, startBlock uint32) ([]extent, error) {
	// Walk leaf nodes looking for matching keys.
	n := v.extents.first
	var out []extent
	for n != 0 {
		node, err := v.extents.node(n)
		if err != nil {
			return nil, err
		}
		for _, rec := range btreeRecords(node) {
			if len(rec) < 12+64 {
				continue
			}
			if rec[2] != forkType || binary.BigEndian.Uint32(rec[4:]) != fileID {
				continue
			}
			keyStart := binary.BigEndian.Uint32(rec[8:])
			if keyStart != startBlock && startBlock != 0 && keyStart < startBlock {
				continue
			}
			data := rec[12:]
			for i := 0; i < 8; i++ {
				e := extent{
					start: binary.BigEndian.Uint32(data[i*8:]),
					count: binary.BigEndian.Uint32(data[i*8+4:]),
				}
				if e.count == 0 {
					break
				}
				out = append(out, e)
			}
			if keyStart >= startBlock && len(out) > 0 {
				return out, nil
			}
		}
		n = binary.BigEndian.Uint32(node[0:])
	}
	return out, nil
}
