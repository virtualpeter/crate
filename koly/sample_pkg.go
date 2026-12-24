package koly

import (
	"encoding/binary"
	"sort"
)

// SamplePkgImage wraps a generated volume whose only payload is the named
// flat .pkg file. data is stored as the file contents.
func SamplePkgImage(fs, name string, data []byte) []byte {
	return SamplePkgsImage(fs, map[string][]byte{name: data})
}

// SamplePkgsImage wraps a generated volume that holds the given .pkg files
// and no .app bundles.
func SamplePkgsImage(fs string, pkgs map[string][]byte) []byte {
	if fs == "apfs" {
		return wrapUDIF(samplePkgAPFSDisk(pkgs), chunkZlib)
	}
	return wrapUDIF(samplePkgHFSDisk(pkgs), chunkZlib)
}

func samplePkgHFSDisk(pkgs map[string][]byte) []byte {
	names := sortedPkgNames(pkgs)
	fileBlocks := uint32(0)
	for _, name := range names {
		fileBlocks += pkgBlocks(pkgs[name])
	}
	blocks := uint32(8) + fileBlocks
	if blocks < 16 {
		blocks = 16
	}
	disk := make([]byte, int(blocks)*genBlock)

	next := uint32(8)
	ents := []catEnt{
		{parent: 1, name: "", folder: true, id: 2, mode: 0040755},
	}
	id := uint32(16)
	for _, name := range names {
		data := pkgs[name]
		n := pkgBlocks(data)
		start := next
		next += n
		copy(disk[int(start)*genBlock:], data)
		ents = append(ents, catEnt{
			parent: 2, name: name, id: id, mode: 0100644,
			data: fileForkN(uint32(len(data)), start, n),
		})
		id++
	}

	writeHFSBTree(disk[2*genBlock:4*genBlock], 3, 0, nil)
	writeHFSBTree(disk[4*genBlock:6*genBlock], 4, 0, catalogRecords(ents))

	hdr := disk[1024 : 1024+512]
	binary.BigEndian.PutUint16(hdr[0:], hfsPlusSig)
	binary.BigEndian.PutUint16(hdr[2:], 4)
	binary.BigEndian.PutUint32(hdr[40:], genBlock)
	binary.BigEndian.PutUint32(hdr[44:], blocks)
	binary.BigEndian.PutUint32(hdr[48:], blocks-next)
	binary.BigEndian.PutUint32(hdr[64:], 30)
	putFork(hdr[192:], 2*genBlock, 2, 2)
	putFork(hdr[272:], 2*genBlock, 2, 4)
	return disk
}

func samplePkgAPFSDisk(pkgs map[string][]byte) []byte {
	names := sortedPkgNames(pkgs)
	fileBlocks := uint32(0)
	for _, name := range names {
		fileBlocks += pkgBlocks(pkgs[name])
	}
	blocks := uint32(16) + fileBlocks
	if blocks < 32 {
		blocks = 32
	}
	disk := make([]byte, int(blocks)*genBlock)

	writeNXPkg(disk[0:genBlock], 1, uint64(blocks))
	writeNXPkg(disk[1*genBlock:2*genBlock], 1, uint64(blocks))
	writeOmap(disk[2*genBlock:3*genBlock], 3)
	writeOmapTree(disk[3*genBlock:4*genBlock], []omapEnt{{1026, 1, 4}})
	writeVolSB(disk[4*genBlock : 5*genBlock])
	writeOmap(disk[5*genBlock:6*genBlock], 6)
	writeOmapTree(disk[6*genBlock:7*genBlock], []omapEnt{{1028, 1, 7}})

	next := uint32(16)
	placed := make([]pkgPlace, 0, len(names))
	for i, name := range names {
		data := pkgs[name]
		n := pkgBlocks(data)
		copy(disk[int(next)*genBlock:], data)
		placed = append(placed, pkgPlace{name: name, id: uint64(16 + i), start: next, blocks: n, size: uint64(len(data))})
		next += n
	}
	writePkgFSTree(disk[7*genBlock:8*genBlock], placed)
	return disk
}

type pkgPlace struct {
	name   string
	id     uint64
	start  uint32
	blocks uint32
	size   uint64
}

func writeNXPkg(b []byte, xid, blocks uint64) {
	writeNX(b, xid)
	binary.LittleEndian.PutUint64(b[40:], blocks)
}

func writePkgFSTree(b []byte, pkgs []pkgPlace) {
	var recs []kv
	addInode := func(id, parent, private uint64, mode uint16, size uint64) {
		key := make([]byte, 8)
		binary.LittleEndian.PutUint64(key, id|uint64(apfsTypeInode)<<60)
		val := make([]byte, 92+24)
		binary.LittleEndian.PutUint64(val[0:], parent)
		binary.LittleEndian.PutUint64(val[8:], private)
		binary.LittleEndian.PutUint32(val[60:], 1)
		binary.LittleEndian.PutUint16(val[80:], mode)
		if size > 0 {
			binary.LittleEndian.PutUint16(val[92:], 1)
			binary.LittleEndian.PutUint16(val[94:], 16)
			val[96] = inoExtDstream
			binary.LittleEndian.PutUint16(val[98:], 8)
			binary.LittleEndian.PutUint64(val[100:], size)
		}
		recs = append(recs, kv{key, val})
	}
	addDrec := func(parent uint64, name string, id uint64) {
		nb := append([]byte(name), 0)
		key := make([]byte, 12+len(nb))
		binary.LittleEndian.PutUint64(key, parent|uint64(apfsTypeDirRec)<<60)
		binary.LittleEndian.PutUint32(key[8:], uint32(len(nb)))
		copy(key[12:], nb)
		val := make([]byte, 18)
		binary.LittleEndian.PutUint64(val[0:], id)
		recs = append(recs, kv{key, val})
	}
	addExt := func(id, length, phys uint64) {
		key := make([]byte, 16)
		binary.LittleEndian.PutUint64(key, id|uint64(apfsTypeFileExt)<<60)
		val := make([]byte, 24)
		binary.LittleEndian.PutUint64(val[0:], length)
		binary.LittleEndian.PutUint64(val[8:], phys)
		recs = append(recs, kv{key, val})
	}

	addInode(2, 1, 2, 0040755, 0)
	for _, p := range pkgs {
		addInode(p.id, 2, p.id, 0100644, p.size)
		addDrec(2, p.name, p.id)
		addExt(p.id, uint64(p.blocks)*genBlock, uint64(p.start))
	}

	binary.LittleEndian.PutUint16(b[32:], 1)
	binary.LittleEndian.PutUint16(b[34:], 0)
	binary.LittleEndian.PutUint32(b[36:], uint32(len(recs)))
	tocLen := len(recs) * 8
	binary.LittleEndian.PutUint16(b[40:], 0)
	binary.LittleEndian.PutUint16(b[42:], uint16(tocLen))
	data := b[56:]
	valEnd := len(data) - 40
	keyOff := 0
	valOff := 0
	for i, r := range recs {
		binary.LittleEndian.PutUint16(data[i*8:], uint16(keyOff))
		binary.LittleEndian.PutUint16(data[i*8+2:], uint16(len(r.key)))
		valOff += len(r.val)
		binary.LittleEndian.PutUint16(data[i*8+4:], uint16(valOff))
		binary.LittleEndian.PutUint16(data[i*8+6:], uint16(len(r.val)))
		copy(data[tocLen+keyOff:], r.key)
		copy(data[valEnd-valOff:], r.val)
		keyOff += len(r.key)
	}
}

func fileForkN(size, start, blocks uint32) fork {
	var f fork
	f.size = uint64(size)
	if size > 0 {
		if blocks == 0 {
			blocks = 1
		}
		f.blocks = blocks
		f.extents[0] = extent{start, blocks}
	}
	return f
}

func pkgBlocks(data []byte) uint32 {
	if len(data) == 0 {
		return 1
	}
	n := (len(data) + genBlock - 1) / genBlock
	return uint32(n)
}

func sortedPkgNames(pkgs map[string][]byte) []string {
	names := make([]string, 0, len(pkgs))
	for name := range pkgs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
