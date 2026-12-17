package gobom

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

// ReadBOM reads a BOM file and returns its entries
func ReadBOM(bomPath string) ([]BOMEntry, error) {
	data, err := os.ReadFile(bomPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read BOM file: %w", err)
	}

	if len(data) < 32 {
		return nil, fmt.Errorf("BOM file too small")
	}

	// Check magic
	if string(data[0:8]) != "BOMStore" {
		return nil, fmt.Errorf("not a BOM file: missing BOMStore magic")
	}

	// Parse header
	header := &BOMHeader{
		Version:        binary.BigEndian.Uint32(data[8:12]),
		NumberOfBlocks: binary.BigEndian.Uint32(data[12:16]),
		IndexOffset:    binary.BigEndian.Uint32(data[16:20]),
		IndexLength:    binary.BigEndian.Uint32(data[20:24]),
		VarsOffset:     binary.BigEndian.Uint32(data[24:28]),
		VarsLength:     binary.BigEndian.Uint32(data[28:32]),
	}

	// Read block table first (needed to resolve var indices)
	if int(header.IndexOffset)+int(header.IndexLength) > len(data) {
		return nil, fmt.Errorf("invalid BOM file: index section out of bounds")
	}

	indexData := data[header.IndexOffset : header.IndexOffset+header.IndexLength]
	numPointers := binary.BigEndian.Uint32(indexData[0:4])

	blockTable := &BOMBlockTable{
		NumberOfBlockTablePointers: numPointers,
		BlockPointers:              make([]BOMPointer, numPointers),
	}

	for i := uint32(0); i < numPointers; i++ {
		ptrOffset := 4 + int(i*8)
		if ptrOffset+8 > len(indexData) {
			break
		}
		// Addresses in block table are absolute file offsets
		absAddr := binary.BigEndian.Uint32(indexData[ptrOffset : ptrOffset+4])
		length := binary.BigEndian.Uint32(indexData[ptrOffset+4 : ptrOffset+8])
		blockTable.BlockPointers[i] = BOMPointer{
			Address: absAddr, // Store absolute address
			Length:  length,
		}
	}

	// Read vars section
	if int(header.VarsOffset)+int(header.VarsLength) > len(data) {
		return nil, fmt.Errorf("invalid BOM file: vars section out of bounds")
	}

	varsData := data[header.VarsOffset : header.VarsOffset+header.VarsLength]
	varsCount := binary.BigEndian.Uint32(varsData[0:4])

	// Find Paths variable
	var pathsTree *BOMTree

	offset := 4
	for i := uint32(0); i < varsCount; i++ {
		if offset+5 > len(varsData) {
			break
		}

		varIndex := binary.BigEndian.Uint32(varsData[offset : offset+4])
		varLength := varsData[offset+4]
		offset += 5

		if offset+int(varLength) > len(varsData) {
			break
		}

		varName := string(varsData[offset : offset+int(varLength)])
		offset += int(varLength)

		if varName == "Paths" {
			// Get the tree data
			if int(varIndex) >= len(blockTable.BlockPointers) {
				continue
			}
			blockPtr := blockTable.BlockPointers[varIndex]
			if blockPtr.Length == 0 {
				continue
			}

			// Address is absolute file offset
			blockOffset := int(blockPtr.Address)
			if blockOffset+int(blockPtr.Length) > len(data) {
				continue
			}

			treeData := data[blockOffset : blockOffset+int(blockPtr.Length)]
			if len(treeData) < 21 {
				continue
			}

			pathsTree = &BOMTree{
				Version:   binary.BigEndian.Uint32(treeData[4:8]),
				Child:     binary.BigEndian.Uint32(treeData[8:12]),
				BlockSize: binary.BigEndian.Uint32(treeData[12:16]),
				PathCount: binary.BigEndian.Uint32(treeData[16:20]),
				Unknown3:  treeData[20],
			}
			break
		}
	}

	if pathsTree == nil {
		return []BOMEntry{}, nil
	}

	// Traverse the paths tree to extract entries
	return extractBOMEntriesFromTree(data, blockTable, pathsTree, header)
}

// BOMEntry represents a single entry in a BOM file
type BOMEntry struct {
	Path     string
	Mode     uint16
	UID      uint32
	GID      uint32
	Size     uint32
	Checksum uint32
	LinkName string
	Type     uint8 // TypeFile, TypeDir, TypeLink, TypeDev
	ModTime  uint32
}

// extractBOMEntriesFromTree extracts entries by traversing the paths tree
func extractBOMEntriesFromTree(data []byte, blockTable *BOMBlockTable, tree *BOMTree, header *BOMHeader) ([]BOMEntry, error) {
	var entries []BOMEntry
	// Addresses in block table are absolute file offsets

	// Get the root paths block
	if int(tree.Child) >= len(blockTable.BlockPointers) {
		return entries, nil
	}

	childPtr := blockTable.BlockPointers[tree.Child]
	if childPtr.Length == 0 {
		return entries, nil
	}

	// Traverse paths tree - first pass: collect all entry information
	pathsStack := []uint32{tree.Child}
	type entryInfo struct {
		entryID   uint32
		parentID  uint32
		fileName  string
		mode      uint16
		uid       uint32
		gid       uint32
		size      uint32
		checksum  uint32
		linkName  string
		entryType uint8
		modTime   uint32
	}
	var allEntries []entryInfo
	parentMap := make(map[uint32]uint32) // id -> parent id
	nameMap := make(map[uint32]string)   // id -> name

	// First pass: collect all entry information
	for len(pathsStack) > 0 {
		blockID := pathsStack[0]
		pathsStack = pathsStack[1:]

		if int(blockID) >= len(blockTable.BlockPointers) {
			continue
		}

		blockPtr := blockTable.BlockPointers[blockID]
		if blockPtr.Length == 0 {
			continue
		}

		// Address is absolute file offset
		blockOffset := int(blockPtr.Address)
		if blockOffset+int(blockPtr.Length) > len(data) {
			continue
		}

		blockData := data[blockOffset : blockOffset+int(blockPtr.Length)]
		if len(blockData) < 12 {
			continue
		}

		isLeaf := binary.BigEndian.Uint16(blockData[0:2])
		count := binary.BigEndian.Uint16(blockData[2:4])
		forward := binary.BigEndian.Uint32(blockData[4:8])
		_ = binary.BigEndian.Uint32(blockData[8:12]) // backward (not used)

		offset := 12
		for i := uint16(0); i < count; i++ {
			if offset+8 > len(blockData) {
				break
			}

			index0 := binary.BigEndian.Uint32(blockData[offset : offset+4])
			index1 := binary.BigEndian.Uint32(blockData[offset+4 : offset+8])
			offset += 8

			// Read file entry (index1)
			if int(index1) >= len(blockTable.BlockPointers) {
				continue
			}
			filePtr := blockTable.BlockPointers[index1]
			if filePtr.Length == 0 {
				continue
			}

			// Address is absolute file offset
			fileOffset := int(filePtr.Address)
			if fileOffset+int(filePtr.Length) > len(data) {
				continue
			}

			fileData := data[fileOffset : fileOffset+int(filePtr.Length)]
			if len(fileData) < 4 {
				continue
			}

			parentID := binary.BigEndian.Uint32(fileData[0:4])
			fileName := ""
			for j := 4; j < len(fileData); j++ {
				if fileData[j] == 0 {
					fileName = string(fileData[4:j])
					break
				}
			}
			if fileName == "" && len(fileData) > 4 {
				fileName = string(fileData[4:])
			}

			// Read path info (index0 -> info1 -> info2)
			if int(index0) >= len(blockTable.BlockPointers) {
				continue
			}
			info1Ptr := blockTable.BlockPointers[index0]
			if info1Ptr.Length == 0 {
				continue
			}

			// Address is absolute file offset
			info1Offset := int(info1Ptr.Address)
			if info1Offset+int(info1Ptr.Length) > len(data) {
				continue
			}

			info1Data := data[info1Offset : info1Offset+int(info1Ptr.Length)]
			if len(info1Data) < 8 {
				continue
			}

			entryID := binary.BigEndian.Uint32(info1Data[0:4])
			info2Index := binary.BigEndian.Uint32(info1Data[4:8])

			if int(info2Index) >= len(blockTable.BlockPointers) {
				continue
			}
			info2Ptr := blockTable.BlockPointers[info2Index]
			if info2Ptr.Length == 0 {
				continue
			}

			// Address is absolute file offset
			info2Offset := int(info2Ptr.Address)
			if info2Offset+int(info2Ptr.Length) > len(data) {
				continue
			}

			info2Data := data[info2Offset : info2Offset+int(info2Ptr.Length)]
			if len(info2Data) < 31 {
				continue
			}

			entryType := info2Data[0]
			mode := binary.BigEndian.Uint16(info2Data[4:6])
			uid := binary.BigEndian.Uint32(info2Data[6:10])
			gid := binary.BigEndian.Uint32(info2Data[10:14])
			modTime := binary.BigEndian.Uint32(info2Data[14:18])
			size := binary.BigEndian.Uint32(info2Data[18:22])
			checksum := binary.BigEndian.Uint32(info2Data[23:27])
			linkNameLength := binary.BigEndian.Uint32(info2Data[27:31])

			linkName := ""
			if linkNameLength > 0 && int(31+linkNameLength) <= len(info2Data) {
				linkName = string(info2Data[31 : 31+int(linkNameLength)])
			}

			// Store entry information for second pass
			nameMap[entryID] = fileName
			if parentID != 0 {
				parentMap[entryID] = parentID
			}

			allEntries = append(allEntries, entryInfo{
				entryID:   entryID,
				parentID:  parentID,
				fileName:  fileName,
				mode:      mode,
				uid:       uid,
				gid:       gid,
				size:      size,
				checksum:  checksum,
				linkName:  linkName,
				entryType: entryType,
				modTime:   modTime,
			})

			// If not a leaf, add to stack
			if isLeaf == 0 {
				pathsStack = append(pathsStack, index0)
			}
		}

		// Follow forward pointer
		if forward != 0 && int(forward) < len(blockTable.BlockPointers) {
			pathsStack = append(pathsStack, forward)
		}
	}

	// Second pass: reconstruct paths now that we have all entry information
	// Process entries in parent-before-child order to ensure parent paths are available
	// Calculate depth for each entry (distance from root)
	entryDepth := make(map[uint32]int)
	var calculateDepth func(id uint32) int
	calculateDepth = func(id uint32) int {
		if depth, exists := entryDepth[id]; exists {
			return depth
		}
		if id == 0 {
			entryDepth[id] = 0
			return 0
		}
		if parent, exists := parentMap[id]; exists {
			depth := calculateDepth(parent) + 1
			entryDepth[id] = depth
			return depth
		}
		entryDepth[id] = 0
		return 0
	}
	for _, info := range allEntries {
		calculateDepth(info.entryID)
	}

	// Sort entries by depth (parents before children)
	// Use a stable sort to preserve original order for entries at the same depth
	sortedEntries := make([]entryInfo, len(allEntries))
	copy(sortedEntries, allEntries)
	// Simple bubble sort by depth (stable)
	for i := 0; i < len(sortedEntries)-1; i++ {
		for j := 0; j < len(sortedEntries)-i-1; j++ {
			depthI := entryDepth[sortedEntries[j].entryID]
			depthJ := entryDepth[sortedEntries[j+1].entryID]
			if depthI > depthJ {
				sortedEntries[j], sortedEntries[j+1] = sortedEntries[j+1], sortedEntries[j]
			}
		}
	}

	fileMap := make(map[uint32]string) // id -> full path
	for _, info := range sortedEntries {
		// Build full path by following parent chain
		components := []string{info.fileName}
		currentParent := info.parentID
		visited := make(map[uint32]bool) // Prevent cycles

		// Follow parent chain to collect component names
		for currentParent != 0 {
			// Prevent infinite loops
			if visited[currentParent] {
				break
			}
			visited[currentParent] = true

			if parentPath, exists := fileMap[currentParent]; exists {
				// Parent's full path is already known - use it directly
				// Remove "./" prefix if present, then prepend all components
				parentPathClean := parentPath
				if strings.HasPrefix(parentPath, "./") {
					parentPathClean = parentPath[2:]
				} else if parentPath == "." {
					parentPathClean = ""
				}

				if parentPathClean != "" {
					// Split parent path into components and prepend them
					parentParts := strings.Split(parentPathClean, "/")
					// Prepend all parent components
					components = append(parentParts, components...)
				}
				// Stop here - we've used the full parent path
				break
			} else if parentName, exists := nameMap[currentParent]; exists {
				// Parent's full path not known yet, but we have its name
				// Use the name directly and continue following the chain
				if parentName != "." {
					components = append([]string{parentName}, components...)
				}
				// Continue following parent chain to root
				if nextParent, exists := parentMap[currentParent]; exists {
					currentParent = nextParent
				} else {
					break
				}
			} else if nextParent, exists := parentMap[currentParent]; exists {
				// Parent not processed yet, but we can follow the chain
				currentParent = nextParent
			} else {
				break
			}
		}

		// Join components to build full path
		fullPath := strings.Join(components, "/")

		// If parent is 0 and fileName is ".", this is the root
		// Otherwise, if parent is 0, we need to add "./" prefix
		if info.parentID == 0 {
			if info.fileName != "." {
				fullPath = "./" + fullPath
			}
		} else {
			// For non-root entries, ensure "./" prefix if not already present
			if !strings.HasPrefix(fullPath, "./") && !strings.HasPrefix(fullPath, ".") {
				fullPath = "./" + fullPath
			}
		}

		fileMap[info.entryID] = fullPath

		entries = append(entries, BOMEntry{
			Path:     fullPath,
			Mode:     info.mode,
			UID:      info.uid,
			GID:      info.gid,
			Size:     info.size,
			Checksum: info.checksum,
			LinkName: info.linkName,
			Type:     info.entryType,
			ModTime:  info.modTime,
		})
	}

	return entries, nil
}
