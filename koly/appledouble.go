package koly

import (
	"encoding/binary"
	"sort"
)

func encodeAppleDouble(attrs map[string][]byte) []byte {
	finder := make([]byte, 32)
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
	nument := 2
	if len(names) > 0 {
		nument = 3
	}
	header := 26 + nument*12
	finderOff := header
	attrOff := finderOff + 32
	attrLen := 0
	if len(names) > 0 {
		attrLen = 36
		for _, name := range names {
			entryLen := 11 + len(name) + 1
			entryLen = (entryLen + 3) &^ 3
			attrLen += entryLen + len(attrs[name])
			attrLen = (attrLen + 3) &^ 3
		}
	}
	rsrcOff := attrOff
	if attrLen > 0 {
		rsrcOff = attrOff + 2 + attrLen
	} else {
		rsrcOff = finderOff + 32
	}
	out := make([]byte, rsrcOff+len(rsrc))
	binary.BigEndian.PutUint32(out[0:], 0x00051607)
	binary.BigEndian.PutUint32(out[4:], 0x00020000)
	binary.BigEndian.PutUint16(out[24:], uint16(nument))
	off := 26
	put := func(id, o, n uint32) {
		binary.BigEndian.PutUint32(out[off:], id)
		binary.BigEndian.PutUint32(out[off+4:], o)
		binary.BigEndian.PutUint32(out[off+8:], n)
		off += 12
	}
	put(9, uint32(finderOff), 32)
	if attrLen > 0 {
		put(3, uint32(attrOff), uint32(2+attrLen))
	}
	put(2, uint32(rsrcOff), uint32(len(rsrc)))
	copy(out[finderOff:], finder)
	if attrLen > 0 {
		p := attrOff + 2
		copy(out[p:], []byte("ATTR"))
		binary.BigEndian.PutUint32(out[p+4:], 0x00051607)
		binary.BigEndian.PutUint32(out[p+24:], uint32(p))
		binary.BigEndian.PutUint32(out[p+28:], uint32(attrLen))
		binary.BigEndian.PutUint16(out[p+34:], uint16(len(names)))
		q := p + 36
		for _, name := range names {
			val := attrs[name]
			entryLen := 11 + len(name) + 1
			entryLen = (entryLen + 3) &^ 3
			binary.BigEndian.PutUint32(out[q:], uint32(q+entryLen+len(val)))
			binary.BigEndian.PutUint32(out[q+4:], uint32(q+entryLen))
			binary.BigEndian.PutUint16(out[q+8:], uint16(len(val)))
			out[q+10] = byte(len(name) + 1)
			copy(out[q+11:], name)
			copy(out[q+entryLen:], val)
			q += entryLen + len(val)
			q = (q + 3) &^ 3
		}
	}
	copy(out[rsrcOff:], rsrc)
	return out
}
