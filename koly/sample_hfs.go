package koly

import (
	"encoding/binary"
	"unicode/utf16"
)

const samplePlist = `<?xml version="1.0"?><plist><dict>
<key>CFBundleIdentifier</key><string>com.example.sample</string>
<key>CFBundleShortVersionString</key><string>1.2.3</string>
</dict></plist>`

func SampleHFSDisk() []byte { return sampleHFSDisk(false) }

func sampleHFSDisk(multi bool) []byte {
	const blocks = 64
	disk := make([]byte, blocks*genBlock)

	// Blocks: 1 allocation, 2-3 extents, 4-5 catalog, 6-7 attributes, 8+ files.
	next := uint32(8)
	allocFile := func(n uint32) (start uint32) {
		start = next
		next += n
		return start
	}

	plist := []byte(samplePlist)
	link := []byte("Info.plist")
	hard := []byte("hard-linked")
	packed := []byte("uncompressed-decmpfs-payload")
	decHeader := make([]byte, 16+len(packed))
	binary.LittleEndian.PutUint32(decHeader[0:], decmpfsMagic)
	binary.LittleEndian.PutUint32(decHeader[4:], 4) // zlib inline; store raw with type 4 needs zlib
	// Use type 4 with a zlib stream of the payload.
	z := encodeChunk(chunkZlib, packed)
	decHeader = make([]byte, 16+len(z))
	binary.LittleEndian.PutUint32(decHeader[0:], decmpfsMagic)
	binary.LittleEndian.PutUint32(decHeader[4:], 4)
	binary.LittleEndian.PutUint64(decHeader[8:], uint64(len(packed)))
	copy(decHeader[16:], z)

	plistBlk := allocFile(1)
	linkBlk := allocFile(1)
	hardBlk := allocFile(1)
	copy(disk[int(plistBlk)*genBlock:], plist)
	copy(disk[int(linkBlk)*genBlock:], link)
	copy(disk[int(hardBlk)*genBlock:], hard)

	writeHFSBTree(disk[2*genBlock:4*genBlock], 3, 0, nil)
	writeHFSBTree(disk[4*genBlock:6*genBlock], 4, 0, catalogRecords(catalogEntries(plistBlk, linkBlk, hardBlk, uint32(len(plist)), uint32(len(link)), uint32(len(hard)), multi)))
	writeAttrs(disk[6*genBlock:8*genBlock], decHeader)

	hdr := disk[1024 : 1024+512]
	binary.BigEndian.PutUint16(hdr[0:], hfsPlusSig)
	binary.BigEndian.PutUint16(hdr[2:], 4)
	binary.BigEndian.PutUint32(hdr[40:], genBlock)
	binary.BigEndian.PutUint32(hdr[44:], blocks)
	binary.BigEndian.PutUint32(hdr[48:], blocks-next)
	binary.BigEndian.PutUint32(hdr[64:], 30)
	putFork(hdr[192:], 2*genBlock, 2, 2)
	putFork(hdr[272:], 2*genBlock, 2, 4)
	putFork(hdr[352:], 2*genBlock, 2, 6)
	return disk
}

type catEnt struct {
	parent uint32
	name   string
	folder bool
	id     uint32
	mode   uint16
	data   fork
	fdType uint32
	linkID uint32
}

func catalogEntries(plistBlk, linkBlk, hardBlk, plistLen, linkLen, hardLen uint32, multi bool) []catEnt {
	ents := []catEnt{
		{parent: 1, name: "", folder: true, id: 2, mode: 0040755},
		{parent: 2, name: "Sample.app", folder: true, id: 16, mode: 0040755},
		{parent: 16, name: "Contents", folder: true, id: 17, mode: 0040755},
		{parent: 17, name: "Info.plist", id: 18, mode: 0100644, data: fileFork(plistLen, plistBlk)},
		{parent: 17, name: "link", id: 19, mode: 0120644, data: fileFork(linkLen, linkBlk), fdType: 0x736c6e6b},
		{parent: 17, name: "hard-a", id: 20, mode: 0100644, fdType: 0x686c6e6b, linkID: 50},
		{parent: 17, name: "hard-b", id: 21, mode: 0100644, fdType: 0x686c6e6b, linkID: 50},
		{parent: 17, name: "packed.txt", id: 22, mode: 0100644},
		{parent: 2, name: "\x00\x00\x00\x00HFS+ Private Data", folder: true, id: 24, mode: 0040000},
		{parent: 24, name: "iNode50", id: 25, mode: 0100644, data: fileFork(hardLen, hardBlk)},
	}
	if multi {
		ents = append(ents, catEnt{parent: 2, name: "Other.app", folder: true, id: 26, mode: 0040755})
	}
	return ents
}

func fileFork(size, start uint32) fork {
	var f fork
	f.size = uint64(size)
	if size > 0 {
		f.blocks = 1
		f.extents[0] = extent{start, 1}
	}
	return f
}

func putFork(b []byte, size uint64, blocks, start uint32) {
	binary.BigEndian.PutUint64(b[0:], size)
	binary.BigEndian.PutUint32(b[12:], blocks)
	if blocks > 0 {
		binary.BigEndian.PutUint32(b[16:], start)
		binary.BigEndian.PutUint32(b[20:], blocks)
	}
}

func catalogRecords(ents []catEnt) [][]byte {
	var recs [][]byte
	for _, e := range ents {
		key := catalogKey(e.parent, e.name)
		var data []byte
		if e.folder {
			data = make([]byte, 88)
			binary.BigEndian.PutUint16(data[0:], catFolder)
			binary.BigEndian.PutUint32(data[8:], e.id)
			binary.BigEndian.PutUint16(data[42:], e.mode)
		} else {
			data = make([]byte, 248)
			binary.BigEndian.PutUint16(data[0:], catFile)
			binary.BigEndian.PutUint32(data[8:], e.id)
			binary.BigEndian.PutUint16(data[42:], e.mode)
			binary.BigEndian.PutUint32(data[44:], e.linkID)
			binary.BigEndian.PutUint32(data[48:], e.fdType)
			putFork(data[88:], e.data.size, e.data.blocks, e.data.extents[0].start)
		}
		recs = append(recs, append(key, data...))
	}
	return recs
}

func catalogKey(parent uint32, name string) []byte {
	u := utf16.Encode([]rune(name))
	keyLen := 6 + 2*len(u)
	b := make([]byte, 2+keyLen)
	binary.BigEndian.PutUint16(b[0:], uint16(keyLen))
	binary.BigEndian.PutUint32(b[2:], parent)
	binary.BigEndian.PutUint16(b[6:], uint16(len(u)))
	for i, c := range u {
		binary.BigEndian.PutUint16(b[8+i*2:], c)
	}
	if len(b)%2 != 0 {
		b = append(b, 0)
	}
	return b
}

func writeAttrs(fork []byte, decHeader []byte) {
	key := attrKey(18, "com.example.note")
	val := []byte("hello-xattr")
	rec := make([]byte, 0, len(key)+16+len(val))
	rec = append(rec, key...)
	data := make([]byte, 16+len(val))
	binary.BigEndian.PutUint32(data[0:], attrInline)
	binary.BigEndian.PutUint32(data[12:], uint32(len(val)))
	copy(data[16:], val)
	rec = append(rec, data...)
	if len(rec)%2 != 0 {
		rec = append(rec, 0)
	}

	dkey := attrKey(22, "com.apple.decmpfs")
	drec := append([]byte{}, dkey...)
	ddata := make([]byte, 16+len(decHeader))
	binary.BigEndian.PutUint32(ddata[0:], attrInline)
	binary.BigEndian.PutUint32(ddata[12:], uint32(len(decHeader)))
	copy(ddata[16:], decHeader)
	drec = append(drec, ddata...)
	if len(drec)%2 != 0 {
		drec = append(drec, 0)
	}
	writeHFSBTree(fork, 8, 0xbc, [][]byte{rec, drec})
}

func attrKey(fileID uint32, name string) []byte {
	u := utf16.Encode([]rune(name))
	keyLen := 12 + 2*len(u)
	b := make([]byte, 2+keyLen)
	binary.BigEndian.PutUint16(b[0:], uint16(keyLen))
	binary.BigEndian.PutUint32(b[4:], fileID)
	binary.BigEndian.PutUint16(b[12:], uint16(len(u)))
	for i, c := range u {
		binary.BigEndian.PutUint16(b[14+i*2:], c)
	}
	if len(b)%2 != 0 {
		b = append(b, 0)
	}
	return b
}

func writeHFSBTree(fork []byte, fileID uint32, keyCompare byte, leaf [][]byte) {
	_ = fileID
	nodeSize := 4096
	header := fork[:nodeSize]
	writeHeaderNode(header, nodeSize, keyCompare, leaf != nil)
	if leaf != nil {
		writeLeaf(fork[nodeSize:2*nodeSize], leaf)
	}
}

func writeHeaderNode(node []byte, nodeSize int, keyCompare byte, hasLeaf bool) {
	node[8] = 1 // header kind
	node[9] = 0
	binary.BigEndian.PutUint16(node[10:], 3)
	rec := make([]byte, 106)
	binary.BigEndian.PutUint16(rec[0:], 1)
	if hasLeaf {
		binary.BigEndian.PutUint16(rec[0:], 2)
		binary.BigEndian.PutUint32(rec[2:], 1)
		binary.BigEndian.PutUint32(rec[10:], 1)
		binary.BigEndian.PutUint32(rec[14:], 1)
	}
	binary.BigEndian.PutUint16(rec[18:], uint16(nodeSize))
	binary.BigEndian.PutUint16(rec[20:], 255)
	binary.BigEndian.PutUint32(rec[22:], 2)
	rec[36] = keyCompare
	writeNodeRecords(node, [][]byte{rec, make([]byte, 128), make([]byte, 8)})
}

func writeLeaf(node []byte, recs [][]byte) {
	node[8] = 0xff
	node[9] = 1
	binary.BigEndian.PutUint16(node[10:], uint16(len(recs)))
	writeNodeRecords(node, recs)
}

func writeNodeRecords(node []byte, recs [][]byte) {
	off := 14
	offsets := make([]int, len(recs)+1)
	for i, rec := range recs {
		offsets[i] = off
		copy(node[off:], rec)
		off += len(rec)
		if off%2 != 0 {
			off++
		}
	}
	offsets[len(recs)] = off
	for i, o := range offsets {
		binary.BigEndian.PutUint16(node[len(node)-2*(i+1):], uint16(o))
	}
}
