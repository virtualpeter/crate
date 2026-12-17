package gobom

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// bomNode represents a node in the file tree
type bomNode struct {
	children       map[string]*bomNode
	nodeType       int // TypeFile, TypeDir, TypeLink
	mode           uint32
	uid            uint32
	gid            uint32
	modTime        uint32
	size           uint32
	checksum       uint32
	linkName       string
	linkNameLength uint32
	name           string
}

// bomStorage represents the BOM storage structure
type bomStorage struct {
	headerSize         uint32
	header             *BOMHeader
	varsSize           uint32
	vars               *BOMVars
	blockTableSize     uint32
	numBlockEntries    uint32
	blockTable         *BOMBlockTable
	freeListSize       uint32
	numFreeListEntries uint32
	freeList           *BOMFreeList
	entrySize          uint32
	entries            []byte
}

// newBOMStorage creates a new BOM storage structure
func newBOMStorage() *bomStorage {
	storage := &bomStorage{
		headerSize: 512,
		header: &BOMHeader{
			Magic:          [8]byte{'B', 'O', 'M', 'S', 't', 'o', 'r', 'e'},
			Version:        1,
			NumberOfBlocks: 0,
		},
		numBlockEntries:    1,
		numFreeListEntries: 0,
		entrySize:          0,
		entries:            make([]byte, 0),
	}

	// Initialize block table with one null entry
	storage.blockTableSize = 4 + (storage.numBlockEntries * 8)
	storage.blockTable = &BOMBlockTable{
		NumberOfBlockTablePointers: storage.numBlockEntries,
		BlockPointers: []BOMPointer{
			{Address: 0, Length: 0}, // First entry must be null
		},
	}

	// Initialize free list with 2 empty pointers
	storage.freeListSize = 4 + (2 * 8)
	storage.freeList = &BOMFreeList{
		NumberOfFreeListPointers: storage.numFreeListEntries,
		FreelistPointers: []BOMPointer{
			{Address: 0, Length: 0},
			{Address: 0, Length: 0},
		},
	}

	// Initialize vars
	storage.varsSize = 4
	storage.vars = &BOMVars{
		Count: 0,
		Vars:  []BOMVar{},
	}

	// Update header offsets
	storage.header.IndexOffset = storage.headerSize + storage.varsSize + storage.entrySize
	storage.header.IndexLength = storage.blockTableSize + storage.freeListSize
	storage.header.VarsOffset = storage.headerSize
	storage.header.VarsLength = storage.varsSize

	return storage
}

// addBlock adds a data block and returns its index
func (bs *bomStorage) addBlock(data []byte) uint32 {
	length := uint32(len(data))

	// Append data to entries
	bs.entries = append(bs.entries, data...)

	// Add block pointer
	bs.blockTable.BlockPointers = append(bs.blockTable.BlockPointers, BOMPointer{
		Address: bs.entrySize, // Will be adjusted when writing
		Length:  length,
	})
	bs.numBlockEntries++
	bs.blockTableSize = 4 + (bs.numBlockEntries * 8)
	bs.blockTable.NumberOfBlockTablePointers = bs.numBlockEntries

	// Update header
	bs.header.NumberOfBlocks++
	bs.header.IndexLength = bs.blockTableSize + bs.freeListSize
	bs.entrySize += length

	return bs.numBlockEntries - 1
}

// addVar adds a variable to the vars section
func (bs *bomStorage) addVar(name string, data []byte) {
	nameBytes := []byte(name)
	varSize := 4 + 1 + len(nameBytes)

	varEntry := BOMVar{
		Index:  bs.addBlock(data),
		Length: uint8(len(nameBytes)),
		Name:   nameBytes,
	}

	bs.vars.Vars = append(bs.vars.Vars, varEntry)
	bs.varsSize += uint32(varSize)
	bs.vars.Count++

	// Update header
	bs.header.IndexOffset = bs.headerSize + bs.varsSize + bs.entrySize
	bs.header.VarsLength = bs.varsSize
}

// write writes the complete BOM structure to a file
func (bs *bomStorage) write(file *os.File) error {
	// Write header
	headerBuf := make([]byte, 32)
	writeBOMHeader(headerBuf, bs.header)
	if _, err := file.Write(headerBuf); err != nil {
		return err
	}

	// Pad header to 512 bytes
	headerPadding := make([]byte, 512-32)
	if _, err := file.Write(headerPadding); err != nil {
		return err
	}

	// Write vars
	varsBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(varsBuf, bs.vars.Count)
	if _, err := file.Write(varsBuf); err != nil {
		return err
	}

	for _, v := range bs.vars.Vars {
		// Write var index
		indexBuf := make([]byte, 4)
		binary.BigEndian.PutUint32(indexBuf, v.Index)
		if _, err := file.Write(indexBuf); err != nil {
			return err
		}
		// Write length
		if _, err := file.Write([]byte{v.Length}); err != nil {
			return err
		}
		// Write name
		if _, err := file.Write(v.Name); err != nil {
			return err
		}
	}

	// Write entries (blocks)
	if len(bs.entries) > 0 {
		if _, err := file.Write(bs.entries); err != nil {
			return err
		}
	}

	// Write block table (adjusting addresses)
	tableBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(tableBuf, bs.blockTable.NumberOfBlockTablePointers)
	if _, err := file.Write(tableBuf); err != nil {
		return err
	}

	for _, ptr := range bs.blockTable.BlockPointers {
		ptrBuf := make([]byte, 8)
		// Adjust address to include header and vars
		adjustedAddr := ptr.Address
		if ptr.Length > 0 {
			adjustedAddr += bs.headerSize + bs.varsSize
		}
		binary.BigEndian.PutUint32(ptrBuf[0:4], adjustedAddr)
		binary.BigEndian.PutUint32(ptrBuf[4:8], ptr.Length)
		if _, err := file.Write(ptrBuf); err != nil {
			return err
		}
	}

	// Write free list
	freeBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(freeBuf, bs.freeList.NumberOfFreeListPointers)
	if _, err := file.Write(freeBuf); err != nil {
		return err
	}

	for _, ptr := range bs.freeList.FreelistPointers {
		ptrBuf := make([]byte, 8)
		binary.BigEndian.PutUint32(ptrBuf[0:4], ptr.Address)
		binary.BigEndian.PutUint32(ptrBuf[4:8], ptr.Length)
		if _, err := file.Write(ptrBuf); err != nil {
			return err
		}
	}

	return nil
}

// mkbom uses POSIX cksum: MSB-first CRC-32 starting at zero and
// incorporating the byte count least-significant byte first.
var cksumTable = func() [256]uint32 {
	var table [256]uint32
	for i := range table {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		table[i] = c
	}
	return table
}()

func cksum(r io.Reader) (uint32, error) {
	var crc uint32
	var length uint64
	var buf [32 * 1024]byte
	for {
		n, err := r.Read(buf[:])
		length += uint64(n)
		for _, b := range buf[:n] {
			crc = crc<<8 ^ cksumTable[byte(crc>>24)^b]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	for ; length > 0; length >>= 8 {
		crc = crc<<8 ^ cksumTable[byte(crc>>24)^byte(length)]
	}
	return ^crc, nil
}

// getFileUIDGID gets the uid and gid from file metadata
// Returns 0, 0 if unable to get the values (e.g., on non-Unix systems)
func getFileUIDGID(path string, info os.FileInfo) (uint32, uint32) {
	// Use Lstat to get symlink info, or Stat for regular files
	var stat *syscall.Stat_t
	var err error

	if info.Mode()&os.ModeSymlink != 0 {
		stat, err = getLstat(path)
	} else {
		stat, err = getStat(path)
	}

	if err != nil {
		return 0, 0
	}

	return uint32(stat.Uid), uint32(stat.Gid)
}

// getStat gets file stat info
func getStat(path string) (*syscall.Stat_t, error) {
	var stat syscall.Stat_t
	err := syscall.Stat(path, &stat)
	if err != nil {
		return nil, err
	}
	return &stat, nil
}

// getLstat gets file stat info without following symlinks
func getLstat(path string) (*syscall.Stat_t, error) {
	var stat syscall.Stat_t
	err := syscall.Lstat(path, &stat)
	if err != nil {
		return nil, err
	}
	return &stat, nil
}

// decOctalToInt converts decimal representation of octal to integer
func decOctalToInt(decRepOctal uint32) uint32 {
	retval := uint32(0)
	n := uint32(1)
	for decRepOctal > 0 {
		digit := decRepOctal - ((decRepOctal / 10) * 10)
		if digit > 7 {
			return 0 // Invalid octal digit
		}
		retval += digit * n
		decRepOctal /= 10
		n *= 8
	}
	return retval
}

// buildTree builds the file tree from directory structure
func buildTree(inputDir string, rootOwnership bool) (*bomNode, int, error) {
	dirs := make(map[string]*bomNode)
	count := 1

	// Add root directory entry
	rootInfo, err := os.Stat(inputDir)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to stat input directory: %w", err)
	}
	rootUID, rootGID := getFileUIDGID(inputDir, rootInfo)
	if rootOwnership {
		rootUID, rootGID = 0, 0
	}
	// Convert Go FileMode to Unix mode format (including file type bits)
	rootMode := uint32(rootInfo.Mode().Perm()) | 0o040000 // Directory type bit

	rootNode := &bomNode{
		children: make(map[string]*bomNode),
		mode:     rootMode,
		uid:      rootUID,
		gid:      rootGID,
		modTime:  uint32(rootInfo.ModTime().Unix()),
		name:     ".",
		nodeType: TypeDir,
	}
	dirs["."] = rootNode

	err = filepath.Walk(inputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(inputDir, path)
		if err != nil {
			return err
		}

		if relPath == "." {
			return nil // Already added above
		}

		// Prefix with "./" to match mkbom format
		pkgPath := "./" + filepath.ToSlash(relPath)

		var uid, gid uint32
		if !rootOwnership {
			uid, gid = getFileUIDGID(path, info)
		}

		// Convert Go FileMode to Unix mode format (including file type bits)
		// Unix modes: 040000=dir, 0100000=file, 0120000=symlink
		mode := uint32(info.Mode().Perm()) // Get permission bits (0755, 0644, etc.)
		if info.IsDir() {
			mode |= 0o040000 // Add directory type bit
		} else if info.Mode()&os.ModeSymlink != 0 {
			mode |= 0o120000 // Add symlink type bit
		} else {
			mode |= 0o100000 // Add regular file type bit
		}

		node := &bomNode{
			children: make(map[string]*bomNode),
			mode:     mode,
			uid:      uid,
			gid:      gid,
			modTime:  uint32(info.ModTime().Unix()),
			name:     pkgPath,
		}

		if info.IsDir() {
			node.nodeType = TypeDir
			dirs[relPath] = node
		} else if info.Mode()&os.ModeSymlink != 0 {
			node.nodeType = TypeLink
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			node.linkName = linkTarget
			node.linkNameLength = uint32(len(linkTarget) + 1)
			node.size = uint32(len(linkTarget))
			node.checksum, _ = cksum(strings.NewReader(linkTarget))
		} else if info.Mode().IsRegular() {
			node.nodeType = TypeFile
			if info.Size() > math.MaxUint32 {
				return fmt.Errorf("%s: file too large for 32-bit BOM size", path)
			}
			node.size = uint32(info.Size())
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			node.checksum, err = cksum(f)
			if err != nil {
				return err
			}
		} else {
			return fmt.Errorf("unsupported file type: %s", path)
		}

		// Walk visits each parent before its children. Never select the parent
		// by iterating a map of descendants: this could create cycles.
		dirs[filepath.Dir(relPath)].children[info.Name()] = node
		count++
		return nil
	})

	if err != nil {
		return nil, 0, err
	}

	return rootNode, count, nil
}

// WriteFullBOM writes a complete BOM file using the full format
// This is the pure Go implementation of BOM generation
func WriteFullBOM(inputDir, outputPath string) error {
	return writeFullBOM(inputDir, outputPath, false)
}

// WritePackageBOM records root:wheel ownership without changing source files.
func WritePackageBOM(inputDir, outputPath string) error {
	return writeFullBOM(inputDir, outputPath, true)
}

func writeFullBOM(inputDir, outputPath string, rootOwnership bool) error {
	root, numPaths, err := buildTree(inputDir, rootOwnership)
	if err != nil {
		return fmt.Errorf("failed to build tree: %w", err)
	}

	storage := newBOMStorage()

	// Add BomInfo
	bomInfoSize := 12 + (1 * 16) // 3 uint32s + 1 BOMInfoEntry
	if numPaths == 0 {
		bomInfoSize = 12 // No entries if empty
	}
	bomInfo := make([]byte, bomInfoSize)
	binary.BigEndian.PutUint32(bomInfo[0:4], 1)                  // version
	binary.BigEndian.PutUint32(bomInfo[4:8], uint32(numPaths+1)) // numberOfPaths
	if numPaths > 0 {
		binary.BigEndian.PutUint32(bomInfo[8:12], 1) // numberOfInfoEntries
		// entries[0].unknown2 = 0 (already zero)
	} else {
		binary.BigEndian.PutUint32(bomInfo[8:12], 0) // numberOfInfoEntries
	}
	storage.addVar("BomInfo", bomInfo)

	// Build and add Paths tree
	if err := addPathsTree(storage, root, numPaths); err != nil {
		return fmt.Errorf("failed to add paths tree: %w", err)
	}

	// Add HLIndex, VIndex, Size64 (empty trees)
	if err := addEmptyTrees(storage); err != nil {
		return fmt.Errorf("failed to add empty trees: %w", err)
	}

	// Write to file
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create BOM file: %w", err)
	}
	defer file.Close()

	return storage.write(file)
}

// addPathsTree adds the Paths tree structure
func addPathsTree(storage *bomStorage, root *bomNode, numPaths int) error {
	tree := &BOMTree{
		Tree:      [4]byte{'t', 'r', 'e', 'e'},
		Version:   1,
		BlockSize: 4096,
		PathCount: uint32(numPaths),
		Unknown3:  0,
	}

	numPathLeaves := int(math.Ceil(float64(numPaths) / 256.0))

	// Create root paths structure
	// Calculate actual size needed, but will pad to 4096 in pathsBuf
	rootPathsSize := 4096 // Use full block size for macOS compatibility
	rootPaths := &BOMPaths{
		IsLeaf:   0,
		Count:    uint16(numPathLeaves),
		Forward:  0,
		Backward: 0,
		Indices:  make([]BOMPathIndices, numPathLeaves),
	}
	var lastPathsID uint32
	var pathsBlocks []uint32 // Track block IDs for paths blocks to update forward pointers

	// The Paths tree is keyed by (parent ID, name). A breadth-first queue
	// keeps siblings contiguous, as required by Apple's lsbom lookups.
	type entry struct {
		parent uint32
		node   *bomNode
		name   string
	}
	queue := []entry{{0, root, "."}}

	var paths *BOMPaths
	var currentPathSize uint32
	var lastFileInfo uint32
	currentPath := 0
	j := 0
	k := 0

	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		parent := item.parent
		argNode := item.node
		nodeName := item.name

		// Track the entry ID for the current node (needed as parent for its children)
		var currentNodeEntryID uint32

		// If this is the root node (parent == 0 and name == "."), process it first
		if parent == 0 && nodeName == "." && argNode.nodeType == TypeDir {
			// Process root node itself
			if k == 0 {
				// Need to create new paths block
				var newPathsID uint32 = 0
				if paths != nil {
					newPathsID = storage.addBlock(pathsBuf(paths, currentPathSize))
					pathsBlocks = append(pathsBlocks, newPathsID)
					rootPaths.Indices[currentPath].Index0 = newPathsID
					rootPaths.Indices[currentPath].Index1 = lastFileInfo
					currentPath++
				}

				nextNum := 256
				if numPaths-j < 256 {
					nextNum = numPaths - j
				}
				if nextNum <= 0 {
					nextNum = 1
				}
				// Use full block size (4096) for macOS compatibility
				currentPathSize = 4096
				paths = &BOMPaths{
					IsLeaf:   1,
					Count:    uint16(nextNum),
					Forward:  0,
					Backward: newPathsID,
					Indices:  make([]BOMPathIndices, nextNum),
				}
				if newPathsID != 0 {
					lastPathsID = newPathsID
				}
			}

			if k >= len(paths.Indices) {
				k = k % len(paths.Indices)
			}

			// Create BOMPathInfo2 for root
			info2Size := 31 + argNode.linkNameLength
			info2 := &BOMPathInfo2{
				Type:           TypeDir,
				Unknown0:       1,
				Architecture:   3,
				Mode:           uint16(argNode.mode), // Mode includes file type bits
				User:           argNode.uid,
				Group:          argNode.gid,
				ModTime:        argNode.modTime,
				Size:           argNode.size,
				Unknown1:       1,
				Checksum:       argNode.checksum,
				LinkNameLength: argNode.linkNameLength,
				LinkName:       []byte(argNode.linkName),
			}
			info2Buf := make([]byte, info2Size)
			writeBOMPathInfo2(info2Buf, info2)
			info2Index := storage.addBlock(info2Buf)

			// Create BOMPathInfo1 for root
			info1 := &BOMPathInfo1{
				ID:    uint32(j + 1),
				Index: info2Index,
			}
			info1Buf := make([]byte, 8)
			writeBOMPathInfo1(info1Buf, info1)
			paths.Indices[k].Index0 = storage.addBlock(info1Buf)

			// Create BOMFileEntry for root - name is "."
			nameBytes := []byte(".")
			fileSize := 4 + len(nameBytes) + 1
			fileEntry := &BOMFileEntry{
				Parent: 0,
				Name:   append(nameBytes, 0),
			}
			fileBuf := make([]byte, fileSize)
			writeBOMFileEntry(fileBuf, fileEntry)
			paths.Indices[k].Index1 = storage.addBlock(fileBuf)
			lastFileInfo = paths.Indices[k].Index1

			// Update parent to the root's entry ID for processing children
			currentNodeEntryID = uint32(j + 1)
			parent = currentNodeEntryID
			j++
			k = (k + 1) % 256
		} else {
			// For non-root nodes, process the node itself first to get its entry ID
			// This ensures we have the correct parent ID for its children
			if k == 0 {
				// Need to create new paths block
				var newPathsID uint32 = 0
				if paths != nil {
					newPathsID = storage.addBlock(pathsBuf(paths, currentPathSize))
					pathsBlocks = append(pathsBlocks, newPathsID)
					rootPaths.Indices[currentPath].Index0 = newPathsID
					rootPaths.Indices[currentPath].Index1 = lastFileInfo
					currentPath++
				}

				nextNum := 256
				if numPaths-j < 256 {
					nextNum = numPaths - j
				}
				if nextNum <= 0 {
					nextNum = 1
				}
				currentPathSize = 4096
				paths = &BOMPaths{
					IsLeaf:   1,
					Count:    uint16(nextNum),
					Forward:  0,
					Backward: newPathsID,
					Indices:  make([]BOMPathIndices, nextNum),
				}
				if newPathsID != 0 {
					lastPathsID = newPathsID
				}
			}

			if k >= len(paths.Indices) {
				k = k % len(paths.Indices)
			}

			// Process the non-root node itself
			info2Size := 31 + argNode.linkNameLength
			info2 := &BOMPathInfo2{
				Type:           uint8(argNode.nodeType),
				Unknown0:       1,
				Architecture:   3,
				Mode:           uint16(argNode.mode),
				User:           argNode.uid,
				Group:          argNode.gid,
				ModTime:        argNode.modTime,
				Size:           argNode.size,
				Unknown1:       1,
				Checksum:       argNode.checksum,
				LinkNameLength: argNode.linkNameLength,
				LinkName:       []byte(argNode.linkName),
			}
			info2Buf := make([]byte, info2Size)
			writeBOMPathInfo2(info2Buf, info2)
			info2Index := storage.addBlock(info2Buf)

			currentNodeEntryID = uint32(j + 1)
			info1 := &BOMPathInfo1{
				ID:    currentNodeEntryID,
				Index: info2Index,
			}
			info1Buf := make([]byte, 8)
			writeBOMPathInfo1(info1Buf, info1)
			paths.Indices[k].Index0 = storage.addBlock(info1Buf)

			// Create BOMFileEntry for the node
			// Extract the last component from the node's path (e.g., "level2" from "./level1/level2")
			nodeFileName := nodeName
			if nodeFileName == "" {
				// For non-root nodes, extract name from argNode.name
				fullPath := argNode.name
				// Remove "./" prefix if present
				if strings.HasPrefix(fullPath, "./") {
					fullPath = fullPath[2:]
				}
				// Get last component
				if strings.Contains(fullPath, "/") {
					parts := strings.Split(fullPath, "/")
					nodeFileName = parts[len(parts)-1]
				} else {
					nodeFileName = fullPath
				}
			}
			nameBytes := []byte(nodeFileName)
			fileSize := 4 + len(nameBytes) + 1
			fileEntry := &BOMFileEntry{
				Parent: parent,
				Name:   append(nameBytes, 0),
			}
			fileBuf := make([]byte, fileSize)
			writeBOMFileEntry(fileBuf, fileEntry)
			paths.Indices[k].Index1 = storage.addBlock(fileBuf)
			lastFileInfo = paths.Indices[k].Index1

			j++
			k = (k + 1) % 256
		}

		childNames := make([]string, 0, len(argNode.children))
		for name := range argNode.children {
			childNames = append(childNames, name)
		}
		sort.Strings(childNames)

		for _, name := range childNames {
			queue = append(queue, entry{currentNodeEntryID, argNode.children[name], name})
		}
	}

	// Save last paths block
	if paths != nil {
		lastPathsID = storage.addBlock(pathsBuf(paths, currentPathSize))
		pathsBlocks = append(pathsBlocks, lastPathsID)

		// Update forward pointers in paths blocks
		for i := 0; i < len(pathsBlocks)-1; i++ {
			blockID := pathsBlocks[i]
			blockPtr := storage.blockTable.BlockPointers[blockID]
			blockData := storage.entries[blockPtr.Address : blockPtr.Address+blockPtr.Length]
			prevPaths := parseBOMPaths(blockData)
			prevPaths.Forward = pathsBlocks[i+1]
			updatedBuf := pathsBuf(prevPaths, blockPtr.Length)
			copy(storage.entries[blockPtr.Address:], updatedBuf)
		}

		if numPathLeaves > 1 {
			rootPaths.Indices[currentPath].Index0 = lastPathsID
			rootPaths.Indices[currentPath].Index1 = lastFileInfo
			tree.Child = storage.addBlock(pathsBuf(rootPaths, uint32(rootPathsSize)))
		} else {
			tree.Child = lastPathsID
		}
	} else {
		// Empty paths - pad to 4096 for macOS compatibility
		emptyPathsSize := 4096
		emptyPaths := &BOMPaths{
			IsLeaf:   1,
			Count:    0,
			Forward:  0,
			Backward: 0,
			Indices:  []BOMPathIndices{},
		}
		tree.Child = storage.addBlock(pathsBuf(emptyPaths, uint32(emptyPathsSize)))
	}

	treeBuf := make([]byte, 21)
	writeBOMTree(treeBuf, tree)
	storage.addVar("Paths", treeBuf)

	return nil
}

// pathsBuf converts BOMPaths to byte buffer
// Blocks should be padded to BlockSize (4096) for macOS compatibility
func pathsBuf(paths *BOMPaths, size uint32) []byte {
	// Pad to 4096 bytes (block size) for macOS compatibility
	blockSize := uint32(4096)
	if size < blockSize {
		size = blockSize
	}
	buf := make([]byte, size)
	writeBOMPaths(buf, paths)
	// Rest of buffer is already zero-initialized
	return buf
}

// parseBOMPaths parses BOMPaths from byte buffer (for updating)
func parseBOMPaths(buf []byte) *BOMPaths {
	paths := &BOMPaths{
		IsLeaf:   binary.BigEndian.Uint16(buf[0:2]),
		Count:    binary.BigEndian.Uint16(buf[2:4]),
		Forward:  binary.BigEndian.Uint32(buf[4:8]),
		Backward: binary.BigEndian.Uint32(buf[8:12]),
	}
	count := int(paths.Count)
	paths.Indices = make([]BOMPathIndices, count)
	for i := 0; i < count; i++ {
		offset := 12 + i*8
		paths.Indices[i].Index0 = binary.BigEndian.Uint32(buf[offset : offset+4])
		paths.Indices[i].Index1 = binary.BigEndian.Uint32(buf[offset+4 : offset+8])
	}
	return paths
}

// addEmptyTrees adds HLIndex, VIndex, and Size64 empty trees
func addEmptyTrees(storage *bomStorage) error {
	emptyPathsSize := 12
	emptyPaths := &BOMPaths{
		IsLeaf:   1,
		Count:    0,
		Forward:  0,
		Backward: 0,
		Indices:  []BOMPathIndices{},
	}
	emptyPathsBuf := pathsBuf(emptyPaths, uint32(emptyPathsSize))
	emptyPathsID := storage.addBlock(emptyPathsBuf)

	// HLIndex
	hlTree := &BOMTree{
		Tree:      [4]byte{'t', 'r', 'e', 'e'},
		Version:   1,
		Child:     emptyPathsID,
		BlockSize: 4096,
		PathCount: 0,
		Unknown3:  0,
	}
	hlTreeBuf := make([]byte, 21)
	writeBOMTree(hlTreeBuf, hlTree)
	storage.addVar("HLIndex", hlTreeBuf)

	// VIndex
	vTree := &BOMTree{
		Tree:      [4]byte{'t', 'r', 'e', 'e'},
		Version:   1,
		Child:     emptyPathsID,
		BlockSize: 128,
		PathCount: 0,
		Unknown3:  0,
	}
	vTreeBuf := make([]byte, 21)
	writeBOMTree(vTreeBuf, vTree)
	vTreeID := storage.addBlock(vTreeBuf)

	vIndex := &BOMVIndex{
		Unknown0:     1,
		IndexToVTree: vTreeID,
		Unknown2:     0,
		Unknown3:     0,
	}
	vIndexBuf := make([]byte, 13)
	binary.BigEndian.PutUint32(vIndexBuf[0:4], vIndex.Unknown0)
	binary.BigEndian.PutUint32(vIndexBuf[4:8], vIndex.IndexToVTree)
	binary.BigEndian.PutUint32(vIndexBuf[8:12], vIndex.Unknown2)
	vIndexBuf[12] = vIndex.Unknown3
	storage.addVar("VIndex", vIndexBuf)

	// Size64
	size64Tree := &BOMTree{
		Tree:      [4]byte{'t', 'r', 'e', 'e'},
		Version:   1,
		Child:     emptyPathsID,
		BlockSize: 4096,
		PathCount: 0,
		Unknown3:  0,
	}
	size64TreeBuf := make([]byte, 21)
	writeBOMTree(size64TreeBuf, size64Tree)
	storage.addVar("Size64", size64TreeBuf)

	return nil
}
