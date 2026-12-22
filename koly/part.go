package koly

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Partition is one slice of the decoded disk.
type Partition struct {
	Index  int
	Name   string
	Type   string
	Start  uint64 // bytes
	Length uint64 // bytes
}

func (img *Image) Partitions() ([]Partition, error) {
	boot, err := img.ReadFull(0, 512)
	if err != nil {
		return nil, err
	}
	if string(boot[:2]) == "ER" {
		return img.apm()
	}
	if len(boot) >= 512 && boot[510] == 0x55 && boot[511] == 0xaa {
		gpt, err := img.ReadFull(512, 512)
		if err == nil && string(gpt[:8]) == "EFI PART" {
			return img.gpt()
		}
	}
	// Bare filesystem with no partition map.
	return []Partition{{Index: 0, Name: "disk", Start: 0, Length: uint64(img.Size())}}, nil
}

func (img *Image) apm() ([]Partition, error) {
	first, err := img.ReadFull(512, 512)
	if err != nil {
		return nil, err
	}
	if string(first[:2]) != "PM" {
		return nil, fmt.Errorf("bad Apple partition map")
	}
	n := int(binary.BigEndian.Uint32(first[4:]))
	var out []Partition
	for i := 0; i < n; i++ {
		b, err := img.ReadFull(int64(512*(i+1)), 512)
		if err != nil {
			return nil, err
		}
		if string(b[:2]) != "PM" {
			break
		}
		start := binary.BigEndian.Uint32(b[8:])
		count := binary.BigEndian.Uint32(b[12:])
		name := cstring(b[16:48])
		typ := cstring(b[48:80])
		out = append(out, Partition{
			Index:  i + 1,
			Name:   name,
			Type:   typ,
			Start:  uint64(start) * sectorSize,
			Length: uint64(count) * sectorSize,
		})
	}
	return out, nil
}

func (img *Image) gpt() ([]Partition, error) {
	hdr, err := img.ReadFull(512, 92)
	if err != nil {
		return nil, err
	}
	entryLBA := binary.LittleEndian.Uint64(hdr[72:])
	nent := binary.LittleEndian.Uint32(hdr[80:])
	esz := binary.LittleEndian.Uint32(hdr[84:])
	if esz < 128 {
		return nil, fmt.Errorf("bad GPT entry size")
	}
	var out []Partition
	for i := uint32(0); i < nent; i++ {
		e, err := img.ReadFull(int64(entryLBA*sectorSize+uint64(i)*uint64(esz)), int(esz))
		if err != nil {
			return nil, err
		}
		if allZero(e[:16]) {
			continue
		}
		first := binary.LittleEndian.Uint64(e[32:])
		last := binary.LittleEndian.Uint64(e[40:])
		name := utf16Name(e[56:128])
		out = append(out, Partition{
			Index:  int(i + 1),
			Name:   name,
			Type:   gptType(e[:16]),
			Start:  first * sectorSize,
			Length: (last - first + 1) * sectorSize,
		})
	}
	return out, nil
}

func gptType(b []byte) string {
	// Apple GUIDs are mixed-endian.
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%012x",
		binary.LittleEndian.Uint32(b[0:]),
		binary.LittleEndian.Uint16(b[4:]),
		binary.LittleEndian.Uint16(b[6:]),
		b[8], b[9], b[10:16])
}

func utf16Name(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

func cstring(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func filesystemPartition(p Partition) bool {
	t := strings.ToLower(p.Type)
	switch {
	case strings.Contains(t, "apple_hfs"), strings.Contains(t, "apple_apfs"):
		return true
	case t == "48465300-0000-11aa-aa11-00306543ecac": // Apple HFS+
		return true
	case t == "7c3457ef-0000-11aa-aa11-00306543ecac": // Apple APFS
		return true
	case p.Type == "" && p.Start == 0:
		return true
	}
	return false
}
