package pkg

import (
	"encoding/binary"
	"fmt"
	"sort"
)

const (
	appleDoubleMagic   = 0x00051607
	appleDoubleVersion = 0x00020000
	appleDoubleFinder  = 9
	appleDoubleRsrc    = 2
	finderInfoSize     = 32
)

// encodeAppleDouble writes the AppleDouble sidecar pkgbuild stores as ._name.
// Finder info and the resource fork occupy their own slots; every other
// attribute goes in the ATTR block, names sorted, each entry padded to 4 bytes.
func encodeAppleDouble(attrs map[string][]byte) []byte {
	finder := make([]byte, finderInfoSize)
	if v := attrs["com.apple.FinderInfo"]; len(v) > 0 {
		copy(finder, v)
	}
	rsrc := attrs["com.apple.ResourceFork"]
	var names []string
	for name := range attrs {
		if name == "com.apple.FinderInfo" || name == "com.apple.ResourceFork" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	// Header, two entry descriptors, Finder info and the 2-byte pad before ATTR.
	const attrStart = 26 + 2*12 + finderInfoSize + 2
	attrLen := 0
	if len(names) > 0 {
		attrLen = 36 // ATTR header through num_attrs
		for _, name := range names {
			attrLen += pad4(11 + len(name) + 1)
		}
		for _, name := range names {
			attrLen += len(attrs[name])
		}
	}
	finderLen := finderInfoSize + 2 + attrLen
	rsrcOff := 50 + finderLen
	total := rsrcOff + len(rsrc)
	out := make([]byte, total)

	binary.BigEndian.PutUint32(out[0:], appleDoubleMagic)
	binary.BigEndian.PutUint32(out[4:], appleDoubleVersion)
	copy(out[8:], "Mac OS X        ")
	binary.BigEndian.PutUint16(out[24:], 2)
	binary.BigEndian.PutUint32(out[26:], appleDoubleFinder)
	binary.BigEndian.PutUint32(out[30:], 50)
	binary.BigEndian.PutUint32(out[34:], uint32(finderLen))
	binary.BigEndian.PutUint32(out[38:], appleDoubleRsrc)
	binary.BigEndian.PutUint32(out[42:], uint32(rsrcOff))
	binary.BigEndian.PutUint32(out[46:], uint32(len(rsrc)))
	copy(out[50:], finder)

	if len(names) > 0 {
		p := attrStart
		copy(out[p:], "ATTR")
		binary.BigEndian.PutUint32(out[p+8:], uint32(total))
		dataStart := attrStart + 36
		for _, name := range names {
			dataStart += pad4(11 + len(name) + 1)
		}
		binary.BigEndian.PutUint32(out[p+12:], uint32(dataStart))
		dataLen := 0
		for _, name := range names {
			dataLen += len(attrs[name])
		}
		binary.BigEndian.PutUint32(out[p+16:], uint32(dataLen))
		binary.BigEndian.PutUint16(out[p+34:], uint16(len(names)))
		p += 36
		off := dataStart
		for _, name := range names {
			val := attrs[name]
			binary.BigEndian.PutUint32(out[p:], uint32(off))
			binary.BigEndian.PutUint32(out[p+4:], uint32(len(val)))
			out[p+10] = byte(len(name) + 1)
			copy(out[p+11:], name)
			p += pad4(11 + len(name) + 1)
			off += len(val)
		}
		for _, name := range names {
			copy(out[dataStart:], attrs[name])
			dataStart += len(attrs[name])
		}
	}
	copy(out[rsrcOff:], rsrc)
	return out
}

func pad4(n int) int { return (n + 3) &^ 3 }

// decodeAppleDouble reads a pkgbuild-style sidecar back into attribute names.
func decodeAppleDouble(data []byte) (map[string][]byte, error) {
	if len(data) < 26 {
		return nil, fmt.Errorf("appledouble: truncated header")
	}
	if binary.BigEndian.Uint32(data[0:]) != appleDoubleMagic {
		return nil, fmt.Errorf("appledouble: bad magic")
	}
	n := int(binary.BigEndian.Uint16(data[24:]))
	if 26+n*12 > len(data) {
		return nil, fmt.Errorf("appledouble: truncated entries")
	}
	attrs := make(map[string][]byte)
	for i := 0; i < n; i++ {
		off := 26 + i*12
		id := binary.BigEndian.Uint32(data[off:])
		start := int(binary.BigEndian.Uint32(data[off+4:]))
		length := int(binary.BigEndian.Uint32(data[off+8:]))
		if start < 0 || length < 0 || start+length > len(data) {
			return nil, fmt.Errorf("appledouble: entry %d overruns the file", id)
		}
		chunk := data[start : start+length]
		switch id {
		case appleDoubleFinder:
			if len(chunk) >= finderInfoSize {
				info := append([]byte(nil), chunk[:finderInfoSize]...)
				if !allZero(info) {
					attrs["com.apple.FinderInfo"] = info
				}
			}
			if i := indexATTR(chunk); i >= 0 {
				if err := decodeATTR(data, chunk[i:], attrs); err != nil {
					return nil, err
				}
			}
		case appleDoubleRsrc:
			if length > 0 {
				attrs["com.apple.ResourceFork"] = append([]byte(nil), chunk...)
			}
		}
	}
	return attrs, nil
}

func indexATTR(chunk []byte) int {
	for i := 0; i+4 <= len(chunk); i++ {
		if string(chunk[i:i+4]) == "ATTR" {
			return i
		}
	}
	return -1
}

func decodeATTR(file, attr []byte, attrs map[string][]byte) error {
	if len(attr) < 36 {
		return fmt.Errorf("appledouble: truncated ATTR header")
	}
	n := int(binary.BigEndian.Uint16(attr[34:]))
	p := 36
	for i := 0; i < n; i++ {
		if p+11 > len(attr) {
			return fmt.Errorf("appledouble: truncated ATTR entry")
		}
		off := int(binary.BigEndian.Uint32(attr[p:]))
		length := int(binary.BigEndian.Uint32(attr[p+4:]))
		namelen := int(attr[p+10])
		if namelen < 1 || p+11+namelen > len(attr) {
			return fmt.Errorf("appledouble: truncated ATTR name")
		}
		name := string(attr[p+11 : p+11+namelen-1])
		if off < 0 || length < 0 || off+length > len(file) {
			return fmt.Errorf("appledouble: attribute %q overruns the file", name)
		}
		attrs[name] = append([]byte(nil), file[off:off+length]...)
		p += pad4(11 + namelen)
	}
	return nil
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
