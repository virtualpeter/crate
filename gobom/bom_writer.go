// SPDX-License-Identifier: MIT

package gobom

import (
	"encoding/binary"
	"errors"
	"math"
)

const (
	bomDataStart  = 512 // 32-byte BOMStore header followed by reserved space
	bomInfoSize   = 7 * 4
	bomTreeSize   = 4 + 4*4 + 1 // "tree", four words, trailing zero byte
	bomVIndexSize = 3*4 + 1

	bomPageSize     = 4096
	bomVPageSize    = 128           // VIndex's empty tree uses smaller pages
	bomLinkPageSize = 64            // one small path tree per hard-link group
	bomPageHeader   = 2 + 2 + 4 + 4 // leaf flag, key count, next and previous page IDs
	bomPairSize     = 4 + 4         // value (or child) and key block IDs
)

type bomWriter struct {
	data  []byte
	index []byte
	next  uint32
}

func bomWords(dst []byte, words ...uint32) {
	for i, word := range words {
		binary.BigEndian.PutUint32(dst[4*i:], word)
	}
}

// Blocks grow into the zeroed image prefix; the index is reserved at the end.
func (w *bomWriter) block(size int) (uint32, []byte) {
	id, off := w.next, len(w.data)
	w.next++
	bomWords(w.index[4+8*id:], uint32(off), uint32(size))
	w.data = w.data[:off+size]
	return id, w.data[off:]
}

func bomMetaSize(m BOMEntry) uint64 {
	if m.Sidecar {
		return 31
	}
	switch m.Type {
	case TypeFile:
		return 31 + 4
	case TypeLink:
		return 31 + uint64(len(m.LinkName)) + 1 + 8
	default:
		return 31
	}
}

type bomPair struct{ value, key uint32 }

func (w *bomWriter) metadata(m BOMEntry) uint32 {
	meta, p := w.block(int(bomMetaSize(m)))
	p[0], p[1] = m.Type, 1
	arch := uint16(15)
	if m.Sidecar {
		arch = 1
	}
	binary.BigEndian.PutUint16(p[2:], arch)
	binary.BigEndian.PutUint16(p[4:], m.Mode)
	// Paths always stores the low word, even when Size64 supplies the full size.
	bomWords(p[6:], m.UID, m.GID, m.ModTime, uint32(m.Size))
	p[22] = 1
	bomWords(p[23:], m.Checksum)
	if m.Type == TypeLink {
		bomWords(p[27:], uint32(len(m.LinkName)+1))
		copy(p[31:], m.LinkName)
	}

	return meta
}

func (w *bomWriter) item(id uint32, item catalogItem, meta uint32) bomPair {
	value, v := w.block(8)
	bomWords(v, id, meta)
	key, k := w.block(4 + len(item.name) + 1)
	bomWords(k, item.parent)
	copy(k[4:], item.name)
	return bomPair{value, key}
}

// HLIndex maps a shared metadata block ID to a tree of NUL-terminated
// "./path" keys. mkbom gives each name its own zero-length value block.
func (w *bomWriter) hardLinks(meta uint32, names []string) bomPair {
	pairs := make([]bomPair, len(names))
	for i, name := range names {
		key, k := w.block(len(name) + 1)
		copy(k, name)
		value, _ := w.block(0)
		pairs[i] = bomPair{value, key}
	}
	key, k := w.block(4)
	bomWords(k, meta)
	value, v := w.block(4)
	bomWords(v, w.tree(pairs, bomLinkPageSize))
	return bomPair{value, key}
}

// Each level replaces its input pairs in place with (page, subtree's last key).
// Splitting evenly keeps the last branch from having just one child.
func (w *bomWriter) tree(level []bomPair, pageSize int) uint32 {
	tree, desc := w.block(bomTreeSize)
	count := uint32(len(level))
	leafMax := (pageSize - bomPageHeader) / bomPairSize
	// A branch's last child needs no separator key.
	for leaf, capacity := true, leafMax; ; leaf, capacity = false, leafMax+1 {
		pages := max(1, (len(level)+capacity-1)/capacity)
		parents := level[:0]
		var prev uint32
		for left := pages; left > 0; left-- {
			n := (len(level) + left - 1) / left
			id, page := w.block(pageSize)
			entries := page[bomPageHeader:]
			keys := n
			if leaf {
				binary.BigEndian.PutUint16(page, 1)
			} else {
				keys--
				bomWords(entries[bomPairSize*keys:], level[keys].value)
			}
			binary.BigEndian.PutUint16(page[2:], uint16(keys))
			if left > 1 {
				bomWords(page[4:], id+1)
			}
			bomWords(page[8:], prev)
			for i, pair := range level[:keys] {
				bomWords(entries[bomPairSize*i:], pair.value, pair.key)
			}
			if pages == 1 {
				copy(desc, "tree")
				bomWords(desc[4:], 1, id, uint32(pageSize), count)
				return tree
			}
			parents = append(parents, bomPair{id, level[n-1].key})
			level = level[n:]
			prev = id
		}
		level = parents
	}
}

func encodeBOM(items []catalogItem) ([]byte, error) {
	const limit = min(math.MaxUint32, math.MaxInt)
	tooLarge := errors.New("gobom: BOM image too large")
	n := uint64(len(items))
	if n >= limit {
		return nil, tooLarge
	}

	// Size the image before allocating or narrowing any lengths to 32 bits.
	size := uint64(bomDataStart + bomInfoSize + bomVIndexSize)
	slots := uint64(1 + 2) // null slot, BomInfo and the VIndex wrapper

	reserveTree := func(count, pageSize uint64) {
		size += bomTreeSize
		slots++
		leafMax := (pageSize - bomPageHeader) / bomPairSize
		for pages := max(1, (count+leafMax-1)/leafMax); ; pages = (pages + leafMax) / (leafMax + 1) {
			size += pages * pageSize
			slots += pages
			if pages == 1 {
				break
			}
		}
	}
	slots += 2 * n // each path has its own value and key, even for hard links
	// mkbom stores only the low 32 bits of the payload sum in BomInfo.
	var total uint32
	var large, groups uint64
	for _, item := range items {
		size += 8 + 5 + uint64(len(item.name))
		if item.aliasOf != 0 {
			continue
		}
		size += bomMetaSize(item.meta)
		slots++
		if len(item.links) > 1 || item.meta.Sidecar {
			groups++
			size += 4 + 4
			slots += 2
			for _, name := range item.links {
				size += uint64(len(name)) + 1
				slots += 2
			}
			reserveTree(uint64(len(item.links)), bomLinkPageSize)
		}
		if item.meta.Size > math.MaxUint32 {
			large++
			size += 4 + 8 // metadata block ID and full byte count
			slots += 2
		}
		if size > limit {
			return nil, tooLarge
		}
		if item.meta.Type == TypeFile || item.meta.Type == TypeLink {
			total += uint32(item.meta.Size)
		}
	}

	reserveTree(n, bomPageSize)
	reserveTree(groups, bomPageSize)
	reserveTree(0, bomVPageSize)
	reserveTree(large, bomPageSize)

	names := [...]string{"BomInfo", "Paths", "HLIndex", "VIndex", "Size64"}
	dirSize := uint64(4)
	for _, name := range names {
		dirSize += 5 + uint64(len(name))
	}
	indexSize := 4 + 8*slots + 4 // slot count, extents, zero free extents
	indexOff := size + dirSize
	if indexOff+indexSize > limit {
		return nil, tooLarge
	}

	image := make([]byte, indexOff+indexSize)
	w := bomWriter{data: image[:bomDataStart:size], index: image[indexOff:], next: 1}
	copy(image, "BOMStore")
	// Only the index counts the null slot; the header counts live blocks.
	bomWords(image[8:], 1, uint32(slots-1), uint32(indexOff), uint32(indexSize), uint32(size), uint32(dirSize))
	bomWords(w.index, uint32(slots))

	info, p := w.block(bomInfoSize)
	bomWords(p, 1, uint32(n+1), 1, 0, 0, total, 0)
	pairs := make([]bomPair, len(items))
	sizes := make([]bomPair, 0, large)
	links := make([]bomPair, 0, groups)
	shared := make(map[uint32]uint32, groups)
	for i, item := range items {
		id := uint32(i + 1)
		if item.aliasOf != 0 {
			pairs[i] = w.item(id, item, shared[item.aliasOf])
			continue
		}
		meta := w.metadata(item.meta)
		pairs[i] = w.item(id, item, meta)
		if len(item.links) > 1 || item.meta.Sidecar {
			shared[id] = meta
			links = append(links, w.hardLinks(meta, item.links))
		}
		if item.meta.Size > math.MaxUint32 {
			// Size64 is keyed by the metadata block, not the path ID.
			// Allocating those blocks in order also sorts the keys.
			key, k := w.block(4)
			bomWords(k, meta)
			value, v := w.block(8)
			binary.BigEndian.PutUint64(v, item.meta.Size)
			sizes = append(sizes, bomPair{value, key})
		}
	}
	paths := w.tree(pairs, bomPageSize)
	hl := w.tree(links, bomPageSize)
	v, vp := w.block(bomVIndexSize)
	bomWords(vp, 1, w.tree(nil, bomVPageSize), 0)
	size64 := w.tree(sizes, bomPageSize)

	dir := image[size:indexOff]
	bomWords(dir, uint32(len(names)))
	dir = dir[4:]
	for i, id := range [...]uint32{info, paths, hl, v, size64} {
		name := names[i]
		bomWords(dir, id)
		dir[4] = byte(len(name))
		copy(dir[5:], name)
		dir = dir[5+len(name):]
	}
	return image, nil
}
