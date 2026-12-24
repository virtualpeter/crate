package aea

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

type aaEntry struct {
	kind    byte
	path    string
	link    string
	uid     uint32
	gid     uint32
	mod     uint32
	hlc     uint64
	size    int64
	dataOff int64
	mtime   time.Time
	hasTime bool
	xattrs  map[string][]byte
}

func (e aaEntry) unixMode() uint32 {
	mode := e.mod
	if mode&0xf000 == 0 {
		switch e.kind {
		case 'D':
			mode |= 0x4000
		case 'L':
			mode |= 0xa000
		default:
			mode |= 0x8000
		}
	}
	return mode
}

func (e aaEntry) modTime(fallback time.Time) time.Time {
	if e.hasTime {
		return e.mtime
	}
	return fallback
}

// parseAAEntry reads one AA01/YAA1 entry from the start of b. It returns
// the entry and the number of bytes consumed. If b is truncated, err is
// errNeedMore.
var errNeedMore = errors.New("need more Apple Archive bytes")

func parseAAEntry(b []byte) (aaEntry, int, error) {
	e, hsz, blobs, err := parseAAHeader(b)
	if err != nil {
		return aaEntry{}, 0, err
	}
	var blobTotal int64
	for _, blob := range blobs {
		blobTotal += blob.size
	}
	if int64(len(b)) < int64(hsz)+blobTotal {
		return aaEntry{}, 0, errNeedMore
	}
	off := int64(hsz)
	for _, blob := range blobs {
		data := b[off : off+blob.size]
		switch blob.key {
		case "DAT":
			e.size = blob.size
			e.dataOff = off
		case "XAT":
			attrs, err := parseXAT(data)
			if err != nil {
				return aaEntry{}, 0, err
			}
			e.xattrs = attrs
		}
		off += blob.size
	}
	if e.kind == 'F' && e.dataOff == 0 && e.size == 0 {
		e.dataOff = int64(hsz)
	}
	return e, int(off), nil
}

func parseAAHeader(b []byte) (aaEntry, int, []aaBlob, error) {
	if len(b) < 6 {
		return aaEntry{}, 0, nil, errNeedMore
	}
	magic := string(b[:4])
	if magic != "AA01" && magic != "YAA1" {
		return aaEntry{}, 0, nil, fmt.Errorf("bad Apple Archive magic %q", magic)
	}
	hsz := int(binary.LittleEndian.Uint16(b[4:]))
	if hsz < 6 {
		return aaEntry{}, 0, nil, errors.New("Apple Archive header is too small")
	}
	if len(b) < hsz {
		return aaEntry{}, 0, nil, errNeedMore
	}
	var (
		e     aaEntry
		blobs []aaBlob
		p     = 6
	)
	for p+4 <= hsz {
		key := string(b[p : p+3])
		typ := b[p+3]
		p += 4
		switch typ {
		case '1', '2', '4', '8':
			n := int(typ - '0')
			if p+n > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated UINT field")
			}
			v := readUint(b[p : p+n])
			p += n
			switch key {
			case "TYP":
				e.kind = byte(v)
			case "UID":
				e.uid = uint32(v)
			case "GID":
				e.gid = uint32(v)
			case "MOD":
				e.mod = uint32(v)
			case "HLC":
				e.hlc = v
			}
		case 'P':
			if p+2 > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated string field")
			}
			n := int(binary.LittleEndian.Uint16(b[p:]))
			p += 2
			if p+n > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated string field")
			}
			s := string(b[p : p+n])
			p += n
			switch key {
			case "PAT":
				e.path = s
			case "LNK":
				e.link = s
			}
		case 'A', 'B', 'C':
			n := 2
			if typ == 'B' {
				n = 4
			} else if typ == 'C' {
				n = 8
			}
			if p+n > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated blob field")
			}
			sz := int64(readUint(b[p : p+n]))
			p += n
			blobs = append(blobs, aaBlob{key: key, size: sz})
		case 'S':
			if p+8 > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated timespec")
			}
			if key == "MTM" {
				e.mtime = time.Unix(int64(binary.LittleEndian.Uint64(b[p:])), 0)
				e.hasTime = true
			}
			p += 8
		case 'T':
			if p+12 > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated timespec")
			}
			if key == "MTM" {
				sec := int64(binary.LittleEndian.Uint64(b[p:]))
				nsec := int64(binary.LittleEndian.Uint32(b[p+8:]))
				e.mtime = time.Unix(sec, nsec)
				e.hasTime = true
			}
			p += 12
		case 'F', 'G', 'H', 'I', 'J':
			n := hashSize(typ)
			if p+n > hsz {
				return aaEntry{}, 0, nil, errors.New("truncated hash field")
			}
			p += n
		case '*':
		default:
			return aaEntry{}, 0, nil, fmt.Errorf("unsupported field %s%c", key, typ)
		}
	}
	if p != hsz {
		return aaEntry{}, 0, nil, errors.New("Apple Archive header size mismatch")
	}
	if e.kind == 0 {
		return aaEntry{}, 0, nil, errors.New("Apple Archive entry missing TYP")
	}
	return e, hsz, blobs, nil
}

type aaBlob struct {
	key  string
	size int64
}

func hashSize(typ byte) int {
	switch typ {
	case 'F':
		return 4
	case 'G':
		return 20
	case 'H':
		return 32
	case 'I':
		return 48
	default:
		return 64
	}
}

func readUint(b []byte) uint64 {
	var v uint64
	for i := len(b) - 1; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}

func parseXAT(b []byte) (map[string][]byte, error) {
	out := map[string][]byte{}
	for len(b) > 0 {
		if len(b) < 5 {
			return nil, errors.New("truncated xattr blob")
		}
		n := int(binary.LittleEndian.Uint32(b))
		if n < 5 || n > len(b) {
			return nil, errors.New("bad xattr record")
		}
		rec := b[:n]
		b = b[n:]
		z := -1
		for i := 4; i < len(rec); i++ {
			if rec[i] == 0 {
				z = i
				break
			}
		}
		if z < 0 {
			return nil, errors.New("xattr name is not terminated")
		}
		out[string(rec[4:z])] = append([]byte(nil), rec[z+1:]...)
	}
	return out, nil
}
