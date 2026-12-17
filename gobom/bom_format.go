package gobom

import (
	"encoding/binary"
)

// BOM format structures based on bomutils bom.h

// BOMHeader represents the main BOM file header
type BOMHeader struct {
	Magic          [8]byte // Always "BOMStore"
	Version        uint32  // Always 1
	NumberOfBlocks uint32  // Number of non-null entries in BOMBlockTable
	IndexOffset    uint32  // Offset to index table
	IndexLength    uint32  // Length of index table
	VarsOffset     uint32  // Offset to vars section
	VarsLength     uint32  // Length of vars section
}

// BOMPointer represents a pointer to a block
type BOMPointer struct {
	Address uint32
	Length  uint32
}

// BOMBlockTable represents the block table
type BOMBlockTable struct {
	NumberOfBlockTablePointers uint32
	BlockPointers              []BOMPointer
}

// BOMFreeList represents the free list
type BOMFreeList struct {
	NumberOfFreeListPointers uint32
	FreelistPointers         []BOMPointer
}

// BOMInfoEntry represents an info entry
type BOMInfoEntry struct {
	Unknown0 uint32
	Unknown1 uint32
	Unknown2 uint32
	Unknown3 uint32
}

// BOMInfo represents the BOM info structure
type BOMInfo struct {
	Version             uint32
	NumberOfPaths       uint32
	NumberOfInfoEntries uint32
	Entries             []BOMInfoEntry
}

// BOMTree represents a BOM tree structure
type BOMTree struct {
	Tree      [4]byte // Always "tree"
	Version   uint32  // Always 1
	Child     uint32  // Index for BOMPaths
	BlockSize uint32  // Always 4096 (or 128 for VIndex)
	PathCount uint32  // Total number of paths
	Unknown3  uint8
}

// BOMVIndex represents a variable index
type BOMVIndex struct {
	Unknown0     uint32
	IndexToVTree uint32
	Unknown2     uint32
	Unknown3     uint8
}

// BOMVar represents a variable entry
type BOMVar struct {
	Index  uint32
	Length uint8
	Name   []byte // Variable length
}

// BOMVars represents the vars section
type BOMVars struct {
	Count uint32
	Vars  []BOMVar // Variable length array
}

// BOMPathIndices represents path indices
type BOMPathIndices struct {
	Index0 uint32 // For leaf: points to BOMPathInfo1, for branch points to BOMPaths
	Index1 uint32 // Always points to BOMFile
}

// BOMPaths represents a paths structure
type BOMPaths struct {
	IsLeaf   uint16
	Count    uint16
	Forward  uint32
	Backward uint32
	Indices  []BOMPathIndices
}

// Node types
const (
	TypeFile = 1
	TypeDir  = 2
	TypeLink = 3
	TypeDev  = 4
)

// BOMPathInfo2 represents detailed path information
type BOMPathInfo2 struct {
	Type           uint8
	Unknown0       uint8
	Architecture   uint16
	Mode           uint16
	User           uint32
	Group          uint32
	ModTime        uint32
	Size           uint32
	Unknown1       uint8
	Checksum       uint32 // For files/links, or DevType for devices
	LinkNameLength uint32
	LinkName       []byte // Variable length
}

// BOMPathInfo1 represents path info level 1
type BOMPathInfo1 struct {
	ID    uint32
	Index uint32 // Pointer to BOMPathInfo2
}

// BOMFileEntry represents a file entry in the BOM format
type BOMFileEntry struct {
	Parent uint32
	Name   []byte // Variable length, null-terminated
}

// writeBOMHeader writes the BOM header in big-endian format
func writeBOMHeader(buf []byte, h *BOMHeader) {
	copy(buf[0:8], h.Magic[:])
	binary.BigEndian.PutUint32(buf[8:12], h.Version)
	binary.BigEndian.PutUint32(buf[12:16], h.NumberOfBlocks)
	binary.BigEndian.PutUint32(buf[16:20], h.IndexOffset)
	binary.BigEndian.PutUint32(buf[20:24], h.IndexLength)
	binary.BigEndian.PutUint32(buf[24:28], h.VarsOffset)
	binary.BigEndian.PutUint32(buf[28:32], h.VarsLength)
}

// writeBOMPointer writes a BOM pointer in big-endian format
func writeBOMPointer(buf []byte, p *BOMPointer) {
	binary.BigEndian.PutUint32(buf[0:4], p.Address)
	binary.BigEndian.PutUint32(buf[4:8], p.Length)
}

// writeBOMTree writes a BOM tree structure in big-endian format
func writeBOMTree(buf []byte, t *BOMTree) {
	copy(buf[0:4], t.Tree[:])
	binary.BigEndian.PutUint32(buf[4:8], t.Version)
	binary.BigEndian.PutUint32(buf[8:12], t.Child)
	binary.BigEndian.PutUint32(buf[12:16], t.BlockSize)
	binary.BigEndian.PutUint32(buf[16:20], t.PathCount)
	buf[20] = t.Unknown3
}

// writeBOMPathInfo2 writes BOMPathInfo2 in big-endian format
func writeBOMPathInfo2(buf []byte, info *BOMPathInfo2) int {
	buf[0] = info.Type
	buf[1] = info.Unknown0
	binary.BigEndian.PutUint16(buf[2:4], info.Architecture)
	binary.BigEndian.PutUint16(buf[4:6], info.Mode)
	binary.BigEndian.PutUint32(buf[6:10], info.User)
	binary.BigEndian.PutUint32(buf[10:14], info.Group)
	binary.BigEndian.PutUint32(buf[14:18], info.ModTime)
	binary.BigEndian.PutUint32(buf[18:22], info.Size)
	buf[22] = info.Unknown1
	binary.BigEndian.PutUint32(buf[23:27], info.Checksum)
	binary.BigEndian.PutUint32(buf[27:31], info.LinkNameLength)
	offset := 31
	if len(info.LinkName) > 0 {
		copy(buf[offset:], info.LinkName)
		offset += len(info.LinkName)
	}
	return offset
}

// writeBOMPathInfo1 writes BOMPathInfo1 in big-endian format
func writeBOMPathInfo1(buf []byte, info *BOMPathInfo1) {
	binary.BigEndian.PutUint32(buf[0:4], info.ID)
	binary.BigEndian.PutUint32(buf[4:8], info.Index)
}

// writeBOMPaths writes BOMPaths structure in big-endian format
func writeBOMPaths(buf []byte, paths *BOMPaths) int {
	binary.BigEndian.PutUint16(buf[0:2], paths.IsLeaf)
	binary.BigEndian.PutUint16(buf[2:4], paths.Count)
	binary.BigEndian.PutUint32(buf[4:8], paths.Forward)
	binary.BigEndian.PutUint32(buf[8:12], paths.Backward)
	offset := 12
	for i := range paths.Indices {
		binary.BigEndian.PutUint32(buf[offset:offset+4], paths.Indices[i].Index0)
		binary.BigEndian.PutUint32(buf[offset+4:offset+8], paths.Indices[i].Index1)
		offset += 8
	}
	return offset
}

// writeBOMFileEntry writes a BOMFileEntry structure
func writeBOMFileEntry(buf []byte, f *BOMFileEntry) int {
	binary.BigEndian.PutUint32(buf[0:4], f.Parent)
	offset := 4
	copy(buf[offset:], f.Name)
	offset += len(f.Name)
	return offset
}
