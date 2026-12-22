package koly

import (
	"encoding/binary"
)

func SampleAPFSDisk() []byte { return sampleAPFSDisk(false) }

func sampleAPFSDisk(multi bool) []byte {
	const blocks = 32
	disk := make([]byte, blocks*genBlock)

	plist := []byte(samplePlist)
	hard := []byte("hard-linked")
	packed := []byte("uncompressed-decmpfs-payload")
	z := encodeChunk(chunkZlib, packed)
	dec := make([]byte, 16+len(z))
	binary.LittleEndian.PutUint32(dec[0:], decmpfsMagic)
	binary.LittleEndian.PutUint32(dec[4:], 4)
	binary.LittleEndian.PutUint64(dec[8:], uint64(len(packed)))
	copy(dec[16:], z)

	copy(disk[16*genBlock:], plist)
	copy(disk[17*genBlock:], hard)

	// Physical layout:
	// 0 nx super, 1 checkpoint, 2 container omap, 3 container omap tree,
	// 4 volume super, 5 volume omap, 6 volume omap tree, 7 fs tree,
	// 16 plist, 17 hard-link data.
	writeNX(disk[0:genBlock], 1)
	writeNX(disk[1*genBlock:2*genBlock], 1)
	writeOmap(disk[2*genBlock:3*genBlock], 3)
	writeOmapTree(disk[3*genBlock:4*genBlock], []omapEnt{{1026, 1, 4}})
	writeVolSB(disk[4*genBlock : 5*genBlock])
	writeOmap(disk[5*genBlock:6*genBlock], 6)
	writeOmapTree(disk[6*genBlock:7*genBlock], []omapEnt{{1028, 1, 7}})
	writeFSTree(disk[7*genBlock:8*genBlock], dec, multi)
	return disk
}

func writeNX(b []byte, xid uint64) {
	binary.LittleEndian.PutUint64(b[16:], xid)
	binary.LittleEndian.PutUint32(b[24:], objPhysical|1) // dummy type
	binary.LittleEndian.PutUint32(b[32:], nxMagic)
	binary.LittleEndian.PutUint32(b[36:], genBlock)
	binary.LittleEndian.PutUint64(b[40:], 32)
	binary.LittleEndian.PutUint32(b[104:], 1) // xp desc blocks
	binary.LittleEndian.PutUint64(b[112:], 1) // xp desc base
	binary.LittleEndian.PutUint64(b[160:], 2) // container omap physical
	binary.LittleEndian.PutUint64(b[184:], 1026)
}

func writeOmap(b []byte, tree uint64) {
	binary.LittleEndian.PutUint32(b[24:], objPhysical|0x0b)
	binary.LittleEndian.PutUint64(b[48:], tree)
}

type omapEnt struct{ oid, xid, paddr uint64 }

func writeOmapTree(b []byte, ents []omapEnt) {
	binary.LittleEndian.PutUint16(b[32:], 1|4) // root, fixed kv
	binary.LittleEndian.PutUint16(b[34:], 0)
	binary.LittleEndian.PutUint32(b[36:], uint32(len(ents)))
	binary.LittleEndian.PutUint16(b[40:], 0)
	binary.LittleEndian.PutUint16(b[42:], uint16(len(ents)*4))
	data := b[56:]
	valEnd := len(data) - 40
	for i, e := range ents {
		koff := i * 16
		voff := (i + 1) * 16
		binary.LittleEndian.PutUint16(data[i*4:], uint16(koff))
		binary.LittleEndian.PutUint16(data[i*4+2:], uint16(voff))
		keyBase := len(ents) * 4
		binary.LittleEndian.PutUint64(data[keyBase+koff:], e.oid)
		binary.LittleEndian.PutUint64(data[keyBase+koff+8:], e.xid)
		binary.LittleEndian.PutUint32(data[valEnd-voff:], 0)
		binary.LittleEndian.PutUint32(data[valEnd-voff+4:], genBlock)
		binary.LittleEndian.PutUint64(data[valEnd-voff+8:], e.paddr)
	}
}

func writeVolSB(b []byte) {
	binary.LittleEndian.PutUint32(b[32:], apfsMagic)
	binary.LittleEndian.PutUint64(b[56:], 1) // case insensitive
	binary.LittleEndian.PutUint64(b[128:], 5)
	binary.LittleEndian.PutUint64(b[136:], 1028)
	copy(b[704:], "Sample")
}

type kv struct{ key, val []byte }

func writeFSTree(b []byte, dec []byte, multi bool) {
	var recs []kv
	addInode := func(id, parent, private uint64, mode uint16, size uint64) {
		key := make([]byte, 8)
		binary.LittleEndian.PutUint64(key, id|uint64(apfsTypeInode)<<60)
		val := make([]byte, 92+24)
		binary.LittleEndian.PutUint64(val[0:], parent)
		binary.LittleEndian.PutUint64(val[8:], private)
		binary.LittleEndian.PutUint32(val[60:], 1)
		binary.LittleEndian.PutUint16(val[80:], mode)
		binary.LittleEndian.PutUint16(val[92:], 1) // xf_num_exts
		binary.LittleEndian.PutUint16(val[94:], 16)
		val[96] = inoExtDstream
		binary.LittleEndian.PutUint16(val[98:], 8)
		binary.LittleEndian.PutUint64(val[100:], size)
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
	addExt := func(id, logical, length, phys uint64) {
		key := make([]byte, 16)
		binary.LittleEndian.PutUint64(key, id|uint64(apfsTypeFileExt)<<60)
		binary.LittleEndian.PutUint64(key[8:], logical)
		val := make([]byte, 24)
		binary.LittleEndian.PutUint64(val[0:], length)
		binary.LittleEndian.PutUint64(val[8:], phys)
		recs = append(recs, kv{key, val})
	}
	addXattr := func(id uint64, name string, data []byte) {
		nb := append([]byte(name), 0)
		key := make([]byte, 10+len(nb))
		binary.LittleEndian.PutUint64(key, id|uint64(apfsTypeXattr)<<60)
		binary.LittleEndian.PutUint16(key[8:], uint16(len(nb)))
		copy(key[10:], nb)
		val := make([]byte, 4+len(data))
		binary.LittleEndian.PutUint16(val[0:], xattrEmbedded)
		binary.LittleEndian.PutUint16(val[2:], uint16(len(data)))
		copy(val[4:], data)
		recs = append(recs, kv{key, val})
	}

	addInode(2, 1, 2, 0040755, 0)
	addInode(16, 2, 16, 0040755, 0)
	addInode(17, 16, 17, 0040755, 0)
	addInode(18, 17, 18, 0100644, uint64(len(samplePlist)))
	addInode(19, 17, 19, 0120755, 0)
	addInode(20, 17, 20, 0100644, uint64(len("hard-linked")))
	addInode(22, 17, 22, 0100644, 0)
	recs[5].val[60] = 2 // hard-link inode nlink, index depends on order
	// nlink is on inode 20; find it
	for i := range recs {
		if binary.LittleEndian.Uint64(recs[i].key)&0x0fffffffffffffff == 20 && recs[i].key[7]>>4 == apfsTypeInode {
			binary.LittleEndian.PutUint32(recs[i].val[60:], 2)
		}
	}

	addDrec(2, "Sample.app", 16)
	if multi {
		addInode(26, 2, 26, 0040755, 0)
		addDrec(2, "Other.app", 26)
	}
	addDrec(16, "Contents", 17)
	addDrec(17, "Info.plist", 18)
	addDrec(17, "link", 19)
	addDrec(17, "hard-a", 20)
	addDrec(17, "hard-b", 20)
	addDrec(17, "packed.txt", 22)
	addExt(18, 0, genBlock, 16)
	addExt(20, 0, genBlock, 17)
	addXattr(18, "com.example.note", []byte("hello-xattr"))
	addXattr(19, "com.apple.fs.symlink", append([]byte("Info.plist"), 0))
	addXattr(22, "com.apple.decmpfs", dec)

	binary.LittleEndian.PutUint16(b[32:], 1) // root, variable kv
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
