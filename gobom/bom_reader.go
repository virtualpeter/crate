package gobom

import (
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"strings"
)

type bomReader struct {
	data, index   []byte
	paths, size64 uint32
}

func openBOM(bomPath string) (*bomReader, error) {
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

	word := binary.BigEndian.Uint32
	index, vars := extent(data, data[16:]), extent(data, data[24:])
	if len(index) < 4 || uint64(word(index)) > uint64((len(index)-4)/8) || len(vars) < 4 {
		return nil, fmt.Errorf("invalid BOM index or variable directory")
	}
	b := &bomReader{data: data, index: index[4 : 4+8*word(index)]}
	count := word(vars)
	vars = vars[4:]
	for range count {
		if len(vars) < 5 || 5+int(vars[4]) > len(vars) {
			return nil, fmt.Errorf("truncated BOM variable")
		}
		end := 5 + int(vars[4])
		switch string(vars[5:end]) {
		case "Paths":
			b.paths = word(vars)
		case "Size64":
			b.size64 = word(vars)
		}
		vars = vars[end:]
	}
	return b, nil
}

// NormalizePackageOwners sets the UID and GID in a freshly generated mkbom
// file to root:wheel. A text listing cannot round-trip shared metadata, the
// hard-link index, or timestamps. Leave every other byte of the BOM intact.
func NormalizePackageOwners(path string) error {
	b, err := openBOM(path)
	if err != nil {
		return err
	}
	err = b.walkPaths(func(_, _, meta []byte) error {
		clear(meta[6:14])
		return nil
	})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b.data, 0644)
}

// ClearRootMode sets the mode of the "." entry to zero, as pkgbuild
// --component does for its synthetic root. Installer then leaves the
// permissions of the install location itself unchanged.
func ClearRootMode(path string) error {
	return ClearModes(path, []string{"."})
}

// ClearModes sets the mode of each named path to zero. Installer then leaves
// an existing directory's permissions and owner unchanged, as it does for a
// component package's install location.
func ClearModes(path string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	b, err := openBOM(path)
	if err != nil {
		return err
	}
	type record struct {
		id, parent uint32
		name       string
		meta       []byte
	}
	var records []record
	word := binary.BigEndian.Uint32
	err = b.walkPaths(func(value, key, meta []byte) error {
		name, _, _ := strings.Cut(string(key[4:]), "\x00")
		records = append(records, record{id: word(value), parent: word(key), name: name, meta: meta})
		return nil
	})
	if err != nil {
		return err
	}
	byID := make(map[uint32]*record, len(records))
	for i := range records {
		byID[records[i].id] = &records[i]
	}
	full := make(map[uint32]string, len(records))
	var resolve func(r *record, seen int) (string, error)
	resolve = func(r *record, seen int) (string, error) {
		if path, ok := full[r.id]; ok {
			return path, nil
		}
		if seen > len(records) {
			return "", fmt.Errorf("cycle in BOM Paths at entry %d", r.id)
		}
		path := r.name
		if parent := byID[r.parent]; r.parent != 0 && parent != nil {
			parentPath, err := resolve(parent, seen+1)
			if err != nil {
				return "", err
			}
			path = parentPath + "/" + r.name
		}
		if path != "." && !strings.HasPrefix(path, "./") {
			path = "./" + path
		}
		full[r.id] = path
		return path, nil
	}
	want := make(map[string]bool, len(names))
	for _, name := range names {
		want[name] = true
	}
	for i := range records {
		path, err := resolve(&records[i], 0)
		if err != nil {
			return err
		}
		if want[path] {
			clear(records[i].meta[4:6])
			delete(want, path)
		}
	}
	if len(want) != 0 {
		missing := make([]string, 0, len(want))
		for name := range want {
			missing = append(missing, name)
		}
		slices.Sort(missing)
		return fmt.Errorf("%s: BOM has no entry for %s", path, strings.Join(missing, ", "))
	}
	return os.WriteFile(path, b.data, 0644)
}

// Owner is a BOM uid and gid pair.
type Owner struct {
	UID, GID uint32
}

// SetOwners writes the UID and GID of each named path. Paths use the same
// "." and "./" names as ClearModes. A missing path is an error.
func SetOwners(path string, owners map[string]Owner) error {
	if len(owners) == 0 {
		return nil
	}
	b, err := openBOM(path)
	if err != nil {
		return err
	}
	type record struct {
		id, parent uint32
		name       string
		meta       []byte
	}
	var records []record
	word := binary.BigEndian.Uint32
	err = b.walkPaths(func(value, key, meta []byte) error {
		name, _, _ := strings.Cut(string(key[4:]), "\x00")
		records = append(records, record{id: word(value), parent: word(key), name: name, meta: meta})
		return nil
	})
	if err != nil {
		return err
	}
	byID := make(map[uint32]*record, len(records))
	for i := range records {
		byID[records[i].id] = &records[i]
	}
	full := make(map[uint32]string, len(records))
	var resolve func(r *record, seen int) (string, error)
	resolve = func(r *record, seen int) (string, error) {
		if path, ok := full[r.id]; ok {
			return path, nil
		}
		if seen > len(records) {
			return "", fmt.Errorf("cycle in BOM Paths at entry %d", r.id)
		}
		path := r.name
		if parent := byID[r.parent]; r.parent != 0 && parent != nil {
			parentPath, err := resolve(parent, seen+1)
			if err != nil {
				return "", err
			}
			path = parentPath + "/" + r.name
		}
		if path != "." && !strings.HasPrefix(path, "./") {
			path = "./" + path
		}
		full[r.id] = path
		return path, nil
	}
	want := make(map[string]Owner, len(owners))
	for name, owner := range owners {
		want[name] = owner
	}
	for i := range records {
		path, err := resolve(&records[i], 0)
		if err != nil {
			return err
		}
		if owner, ok := want[path]; ok {
			binary.BigEndian.PutUint32(records[i].meta[6:], owner.UID)
			binary.BigEndian.PutUint32(records[i].meta[10:], owner.GID)
			delete(want, path)
		}
	}
	if len(want) != 0 {
		missing := make([]string, 0, len(want))
		for name := range want {
			missing = append(missing, name)
		}
		slices.Sort(missing)
		return fmt.Errorf("%s: BOM has no entry for %s", path, strings.Join(missing, ", "))
	}
	return os.WriteFile(path, b.data, 0644)
}

// ReadBOM reads a BOM file and returns its entries, including 64-bit sizes.
func ReadBOM(bomPath string) ([]BOMEntry, error) {
	b, err := openBOM(bomPath)
	if err != nil {
		return nil, err
	}
	if b.paths == 0 {
		return []BOMEntry{}, nil
	}

	// Older BOMs may omit Size64. Resolve it first, regardless of directory order.
	sizes := make(map[uint32]uint64)
	if b.size64 != 0 {
		err := b.walkTree("Size64", b.size64, func(value, key []byte) error {
			if len(key) != 4 || len(value) != 8 {
				return fmt.Errorf("invalid BOM Size64 record")
			}
			sizes[binary.BigEndian.Uint32(key)] = binary.BigEndian.Uint64(value)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return b.readPaths(sizes)
}

// The header and index both use (absolute offset, length) pairs.
func extent(data, pair []byte) []byte {
	start := binary.BigEndian.Uint32(pair)
	end := uint64(start) + uint64(binary.BigEndian.Uint32(pair[4:]))
	if end > uint64(len(data)) {
		return nil
	}
	return data[start:end]
}

func (b bomReader) block(id uint32) []byte {
	if id == 0 || id >= uint32(len(b.index)/8) {
		return nil
	}
	return extent(b.data, b.index[8*id:])
}

// Descend to the leftmost leaf, then follow the linked leaves once.
// Branch keys are separators and do not represent entries.
func (b bomReader) walkTree(name string, id uint32, visit func(value, key []byte) error) error {
	tree := b.block(id)
	if len(tree) < 21 || string(tree[:4]) != "tree" {
		return fmt.Errorf("invalid BOM %s tree", name)
	}
	word := binary.BigEndian.Uint32
	seen := make(map[uint32]bool)
	for pageID := word(tree[8:]); pageID != 0; {
		page := b.block(pageID)
		if len(page) < 12 || seen[pageID] {
			return fmt.Errorf("invalid BOM %s page %d", name, pageID)
		}
		seen[pageID] = true
		if binary.BigEndian.Uint16(page) == 0 {
			if len(page) < 16 || word(page[12:]) == 0 {
				return fmt.Errorf("missing child in BOM %s page %d", name, pageID)
			}
			pageID = word(page[12:])
			continue
		}
		count := int(binary.BigEndian.Uint16(page[2:]))
		if count > (len(page)-12)/8 {
			return fmt.Errorf("truncated BOM %s leaf %d", name, pageID)
		}
		for i := range count {
			pair := page[12+8*i:]
			if err := visit(b.block(word(pair)), b.block(word(pair[4:]))); err != nil {
				return err
			}
		}
		pageID = word(page[4:])
	}
	return nil
}

// BOMEntry represents a single entry in a BOM file
type BOMEntry struct {
	Path     string
	Mode     uint16
	UID      uint32
	GID      uint32
	Size     uint64 // Full byte count, including any Size64 override.
	Checksum uint32
	LinkName string
	Type     uint8 // TypeFile, TypeDir, TypeLink, TypeDev
	ModTime  uint32
	Sidecar  bool // AppleDouble ._ entry: architecture 1 and a 31-byte record
}

func (b bomReader) walkPaths(visit func(value, key, meta []byte) error) error {
	return b.walkTree("Paths", b.paths, func(value, key []byte) error {
		if len(value) < 8 || len(key) < 4 {
			return fmt.Errorf("truncated BOM Paths record")
		}
		metaID := binary.BigEndian.Uint32(value[4:])
		meta := b.block(metaID)
		if len(meta) < 31 {
			return fmt.Errorf("truncated BOM metadata block %d", metaID)
		}
		return visit(value, key, meta)
	})
}

// Each Paths key holds the parent's entry ID and the leaf name. The root
// entry "." has parent 0. Emit parents before children, preserving tree
// order within each depth.
func (b bomReader) readPaths(sizes map[uint32]uint64) ([]BOMEntry, error) {
	type record struct {
		id, parent uint32
		name       string
		entry      BOMEntry
	}
	var records []record
	word := binary.BigEndian.Uint32
	err := b.walkPaths(func(value, key, meta []byte) error {
		metaID := word(value[4:])
		size, ok := sizes[metaID]
		if !ok {
			size = uint64(word(meta[18:]))
		}
		var linkName string
		if length := word(meta[27:]); meta[0] == TypeLink && uint64(length) <= uint64(len(meta)-31) {
			linkName = strings.TrimSuffix(string(meta[31:31+int(length)]), "\x00")
		}
		name, _, _ := strings.Cut(string(key[4:]), "\x00")
		records = append(records, record{
			id:     word(value),
			parent: word(key),
			name:   name,
			entry: BOMEntry{
				Mode:     binary.BigEndian.Uint16(meta[4:]),
				UID:      word(meta[6:]),
				GID:      word(meta[10:]),
				Size:     size,
				Checksum: word(meta[23:]),
				LinkName: linkName,
				Type:     meta[0],
				ModTime:  word(meta[14:]),
				Sidecar:  binary.BigEndian.Uint16(meta[2:]) == 1,
			},
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	byID := make(map[uint32]*record, len(records))
	for i := range records {
		byID[records[i].id] = &records[i]
	}
	paths := make(map[uint32]string, len(records))
	depths := make(map[uint32]int, len(records))
	var resolve func(r *record, seen int) (string, int, error)
	resolve = func(r *record, seen int) (string, int, error) {
		if path, ok := paths[r.id]; ok {
			return path, depths[r.id], nil
		}
		if seen > len(records) {
			return "", 0, fmt.Errorf("cycle in BOM Paths at entry %d", r.id)
		}
		path, depth := r.name, 0
		if parent := byID[r.parent]; r.parent != 0 && parent != nil {
			parentPath, parentDepth, err := resolve(parent, seen+1)
			if err != nil {
				return "", 0, err
			}
			path, depth = parentPath+"/"+r.name, parentDepth+1
		}
		if path != "." && !strings.HasPrefix(path, "./") {
			path = "./" + path
		}
		paths[r.id], depths[r.id] = path, depth
		return path, depth, nil
	}
	for i := range records {
		if _, _, err := resolve(&records[i], 0); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(records, func(a, b record) int {
		return depths[a.id] - depths[b.id]
	})
	entries := make([]BOMEntry, len(records))
	for i, r := range records {
		entries[i] = r.entry
		entries[i].Path = paths[r.id]
	}
	return entries, nil
}
