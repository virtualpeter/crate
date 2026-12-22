package koly

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sync"
)

const (
	sectorSize = 512
	kolySize   = 512
	mishHeader = 204
	mishRun    = 40
)

type Image struct {
	ra       io.ReaderAt
	closer   io.Closer
	size     int64
	sectors  uint64
	dataFork uint64
	tables   []blkxTable
	cache    map[cacheKey][]byte
	mu       sync.Mutex
}

type cacheKey struct {
	table, run int
}

type blkxTable struct {
	name       string
	first      uint64
	count      uint64
	dataOffset uint64
	runs       []blkxRun
}

type blkxRun struct {
	kind           uint32
	first, count   uint64
	offset, length uint64
}

// Open reads a UDIF or raw disk image.
func Open(path string) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	img := &Image{ra: f, closer: f, size: st.Size(), cache: map[cacheKey][]byte{}}
	if err := img.load(); err != nil {
		f.Close()
		return nil, err
	}
	return img, nil
}

// OpenReader reads a UDIF or raw disk image from r.
func OpenReader(r io.ReaderAt, size int64) (*Image, error) {
	img := &Image{ra: r, size: size, cache: map[cacheKey][]byte{}}
	if err := img.load(); err != nil {
		return nil, err
	}
	return img, nil
}

func (img *Image) Close() error {
	if img.closer == nil {
		return nil
	}
	err := img.closer.Close()
	img.closer = nil
	img.ra = nil
	return err
}

func (img *Image) Size() int64 { return int64(img.sectors) * sectorSize }

func (img *Image) load() error {
	if img.size >= kolySize {
		var trailer [kolySize]byte
		if _, err := img.ra.ReadAt(trailer[:], img.size-kolySize); err != nil {
			return err
		}
		if string(trailer[:4]) == "koly" {
			return img.loadUDIF(trailer[:])
		}
		if string(trailer[:8]) == "encrcdsa" || looksEncrypted(img) {
			return fmt.Errorf("encrypted disk images are not supported")
		}
	}
	if img.size%sectorSize != 0 {
		return fmt.Errorf("not a disk image")
	}
	img.sectors = uint64(img.size / sectorSize)
	img.tables = []blkxTable{{
		name:  "raw",
		count: img.sectors,
		runs:  []blkxRun{{kind: chunkRaw, count: img.sectors, length: uint64(img.size)}},
	}}
	return nil
}

func looksEncrypted(img *Image) bool {
	var mag [8]byte
	if _, err := img.ra.ReadAt(mag[:], 0); err != nil {
		return false
	}
	return string(mag[:]) == "encrcdsa"
}

func (img *Image) loadUDIF(tr []byte) error {
	if binary.BigEndian.Uint32(tr[4:]) != 4 {
		return fmt.Errorf("unsupported UDIF version")
	}
	segCount := binary.BigEndian.Uint32(tr[60:])
	if segCount > 1 {
		return fmt.Errorf("segmented disk images are not supported")
	}
	img.dataFork = binary.BigEndian.Uint64(tr[24:])
	xmlOff := binary.BigEndian.Uint64(tr[216:])
	xmlLen := binary.BigEndian.Uint64(tr[224:])
	img.sectors = binary.BigEndian.Uint64(tr[492:])
	if xmlLen == 0 || xmlOff+xmlLen > uint64(img.size) {
		return fmt.Errorf("UDIF image has no XML block table")
	}
	xml := make([]byte, xmlLen)
	if _, err := img.ra.ReadAt(xml, int64(xmlOff)); err != nil {
		return err
	}
	root, err := parseXMLPlist(xml)
	if err != nil {
		return fmt.Errorf("UDIF plist: %w", err)
	}
	rf := root.dict["resource-fork"]
	if rf == nil {
		return fmt.Errorf("UDIF plist has no resource-fork")
	}
	blkx := rf.dict["blkx"]
	if blkx == nil {
		return fmt.Errorf("UDIF plist has no blkx table")
	}
	for _, item := range blkx.kids {
		data := item.dict["Data"]
		if data == nil {
			continue
		}
		tab, err := parseMish([]byte(data.text))
		if err != nil {
			return err
		}
		if name := item.dict["Name"]; name != nil {
			tab.name = name.text
		}
		img.tables = append(img.tables, tab)
	}
	if len(img.tables) == 0 {
		return fmt.Errorf("UDIF image has no block tables")
	}
	return nil
}

func parseMish(b []byte) (blkxTable, error) {
	var t blkxTable
	if len(b) < mishHeader || string(b[:4]) != "mish" {
		return t, fmt.Errorf("bad mish table")
	}
	t.first = binary.BigEndian.Uint64(b[8:])
	t.count = binary.BigEndian.Uint64(b[16:])
	t.dataOffset = binary.BigEndian.Uint64(b[24:])
	n := int(binary.BigEndian.Uint32(b[200:]))
	if mishHeader+n*mishRun > len(b) {
		return t, fmt.Errorf("truncated mish table")
	}
	for i := 0; i < n; i++ {
		r := b[mishHeader+i*mishRun:]
		run := blkxRun{
			kind:   binary.BigEndian.Uint32(r[0:]),
			first:  binary.BigEndian.Uint64(r[8:]),
			count:  binary.BigEndian.Uint64(r[16:]),
			offset: binary.BigEndian.Uint64(r[24:]),
			length: binary.BigEndian.Uint64(r[32:]),
		}
		if run.kind == chunkComment || run.kind == chunkEnd {
			continue
		}
		t.runs = append(t.runs, run)
	}
	return t, nil
}

func (img *Image) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset")
	}
	n := 0
	for n < len(p) {
		if off+int64(n) >= img.Size() {
			if n == 0 {
				return 0, io.EOF
			}
			return n, io.EOF
		}
		sector := uint64(off+int64(n)) / sectorSize
		secOff := int((off + int64(n)) % sectorSize)
		buf, err := img.sector(sector)
		if err != nil {
			return n, err
		}
		c := copy(p[n:], buf[secOff:])
		n += c
	}
	return n, nil
}

func (img *Image) sector(sector uint64) ([]byte, error) {
	ti, ri, run, err := img.findRun(sector)
	if err != nil {
		return nil, err
	}
	data, err := img.runBytes(ti, ri, run)
	if err != nil {
		return nil, err
	}
	off := int(sector-img.tables[ti].first-run.first) * sectorSize
	if off+sectorSize > len(data) {
		return nil, fmt.Errorf("sector %d is outside its run", sector)
	}
	return data[off : off+sectorSize], nil
}

func (img *Image) findRun(sector uint64) (int, int, blkxRun, error) {
	for ti, tab := range img.tables {
		if sector < tab.first || sector >= tab.first+tab.count {
			continue
		}
		rel := sector - tab.first
		for ri, run := range tab.runs {
			if rel >= run.first && rel < run.first+run.count {
				return ti, ri, run, nil
			}
		}
	}
	return 0, 0, blkxRun{}, fmt.Errorf("sector %d is not mapped", sector)
}

func (img *Image) runBytes(ti, ri int, run blkxRun) ([]byte, error) {
	img.mu.Lock()
	defer img.mu.Unlock()
	key := cacheKey{ti, ri}
	if b, ok := img.cache[key]; ok {
		return b, nil
	}
	outLen := int(run.count) * sectorSize
	var stored []byte
	if run.kind != chunkZero && run.kind != chunkIgnore {
		stored = make([]byte, run.length)
		off := int64(img.dataFork + img.tables[ti].dataOffset + run.offset)
		if _, err := img.ra.ReadAt(stored, off); err != nil {
			return nil, err
		}
	}
	out, err := decodeChunk(run.kind, stored, outLen)
	if err != nil {
		return nil, err
	}
	if len(img.cache) > 32 {
		img.cache = map[cacheKey][]byte{}
	}
	img.cache[key] = out
	return out, nil
}

// ReadFull reads n bytes at off.
func (img *Image) ReadFull(off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := img.ReadAt(b, off)
	return b, err
}
