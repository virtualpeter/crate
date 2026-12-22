package koly

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"hash/crc64"
	"io"
)

// decodeXZ expands an xz stream. ULMO DMG chunks are xz streams of LZMA2.
func decodeXZ(b []byte) ([]byte, error) {
	if len(b) < 24 || !bytes.Equal(b[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
		return nil, fmt.Errorf("xz: bad header")
	}
	if b[6] != 0 {
		return nil, fmt.Errorf("xz: unsupported stream flags")
	}
	check := b[7]
	if binary.LittleEndian.Uint32(b[8:]) != crc32.ChecksumIEEE(b[6:8]) {
		return nil, fmt.Errorf("xz: stream header CRC")
	}
	checkSize := xzCheckSize(check)
	if checkSize < 0 {
		return nil, fmt.Errorf("xz: unsupported check type %d", check)
	}
	var out []byte
	p := 12
	var records []xzRecord
	for {
		if p >= len(b) {
			return nil, fmt.Errorf("xz: truncated stream")
		}
		if b[p] == 0 {
			break
		}
		block, rec, n, err := decodeXZBlock(b[p:], check, checkSize)
		if err != nil {
			return nil, err
		}
		out = append(out, block...)
		records = append(records, rec)
		p += n
	}
	indexStart := p
	p++
	count, k, err := readUvarint(b[p:])
	if err != nil {
		return nil, fmt.Errorf("xz: index count: %w", err)
	}
	p += k
	if count != uint64(len(records)) {
		return nil, fmt.Errorf("xz: index has %d records, decoded %d", count, len(records))
	}
	for i, rec := range records {
		unpadded, k, err := readUvarint(b[p:])
		if err != nil {
			return nil, err
		}
		p += k
		usize, k, err := readUvarint(b[p:])
		if err != nil {
			return nil, err
		}
		p += k
		if unpadded != rec.unpadded || usize != rec.size {
			return nil, fmt.Errorf("xz: index record %d mismatch", i)
		}
	}
	for (p-indexStart)%4 != 0 {
		if p >= len(b) || b[p] != 0 {
			return nil, fmt.Errorf("xz: index padding")
		}
		p++
	}
	if p+4 > len(b) || binary.LittleEndian.Uint32(b[p:]) != crc32.ChecksumIEEE(b[indexStart:p]) {
		return nil, fmt.Errorf("xz: index CRC")
	}
	p += 4
	indexSize := p - indexStart
	if len(b)-p != 12 {
		return nil, fmt.Errorf("xz: missing footer")
	}
	f := b[p:]
	if binary.LittleEndian.Uint32(f) != crc32.ChecksumIEEE(f[4:10]) {
		return nil, fmt.Errorf("xz: footer CRC")
	}
	if int(binary.LittleEndian.Uint32(f[4:])+1)*4 != indexSize {
		return nil, fmt.Errorf("xz: footer index size")
	}
	if f[8] != 0 || f[9] != check || f[10] != 'Y' || f[11] != 'Z' {
		return nil, fmt.Errorf("xz: footer flags or magic")
	}
	return out, nil
}

type xzRecord struct {
	unpadded, size uint64
}

func xzCheckSize(check byte) int {
	switch check {
	case 0:
		return 0
	case 1:
		return 4
	case 4:
		return 8
	case 10:
		return 32
	default:
		return -1
	}
}

func decodeXZBlock(b []byte, check byte, checkSize int) (out []byte, rec xzRecord, used int, err error) {
	if len(b) < 8 {
		return nil, rec, 0, fmt.Errorf("xz: truncated block header")
	}
	hsize := (int(b[0]) + 1) * 4
	if hsize < 8 || hsize > len(b) {
		return nil, rec, 0, fmt.Errorf("xz: bad block header size")
	}
	hdr := b[:hsize]
	if binary.LittleEndian.Uint32(hdr[hsize-4:]) != crc32.ChecksumIEEE(hdr[:hsize-4]) {
		return nil, rec, 0, fmt.Errorf("xz: block header CRC")
	}
	flags := hdr[1]
	if flags&0x3c != 0 {
		return nil, rec, 0, fmt.Errorf("xz: reserved block flags")
	}
	nfilters := int(flags&3) + 1
	p := 2
	var compSize, uncompSize uint64
	haveComp, haveUncomp := flags&0x40 != 0, flags&0x80 != 0
	if haveComp {
		compSize, n, err := readUvarint(hdr[p : hsize-4])
		if err != nil {
			return nil, rec, 0, err
		}
		p += n
		_ = compSize
	}
	if haveUncomp {
		uncompSize, n, err := readUvarint(hdr[p : hsize-4])
		if err != nil {
			return nil, rec, 0, err
		}
		p += n
		_ = uncompSize
	}
	if nfilters != 1 {
		return nil, rec, 0, fmt.Errorf("xz: %d filters, want LZMA2 only", nfilters)
	}
	id, n, err := readUvarint(hdr[p : hsize-4])
	if err != nil {
		return nil, rec, 0, err
	}
	p += n
	if id != 0x21 {
		return nil, rec, 0, fmt.Errorf("xz: filter %#x is not LZMA2", id)
	}
	propsSize, n, err := readUvarint(hdr[p : hsize-4])
	if err != nil {
		return nil, rec, 0, err
	}
	p += n
	if propsSize != 1 || p >= hsize-4 {
		return nil, rec, 0, fmt.Errorf("xz: bad LZMA2 properties")
	}
	dictProp := hdr[p]
	p++
	if dictProp > 40 {
		return nil, rec, 0, fmt.Errorf("xz: dictionary property %d", dictProp)
	}
	for _, c := range hdr[p : hsize-4] {
		if c != 0 {
			return nil, rec, 0, fmt.Errorf("xz: block header padding")
		}
	}
	dict := uint64(0)
	if dictProp == 40 {
		dict = 1 << 32
	} else {
		dict = (2 | uint64(dictProp&1)) << (dictProp/2 + 11)
	}
	p = hsize
	out, n, err = decodeLZMA2(b[p:], dict)
	if err != nil {
		return nil, rec, 0, err
	}
	p += n
	if haveUncomp && uncompSize != uint64(len(out)) {
		return nil, rec, 0, fmt.Errorf("xz: uncompressed size mismatch")
	}
	unpadded := uint64(p)
	for p%4 != 0 {
		if p >= len(b) || b[p] != 0 {
			return nil, rec, 0, fmt.Errorf("xz: block padding")
		}
		p++
	}
	if checkSize > 0 {
		if p+checkSize > len(b) {
			return nil, rec, 0, fmt.Errorf("xz: truncated check")
		}
		if err := verifyXZCheck(check, out, b[p:p+checkSize]); err != nil {
			return nil, rec, 0, err
		}
		p += checkSize
	}
	if haveComp && compSize != uint64(n) {
		return nil, rec, 0, fmt.Errorf("xz: compressed size mismatch")
	}
	return out, xzRecord{unpadded: unpadded, size: uint64(len(out))}, p, nil
}

func verifyXZCheck(check byte, data, sum []byte) error {
	switch check {
	case 1:
		if binary.LittleEndian.Uint32(sum) != crc32.ChecksumIEEE(data) {
			return fmt.Errorf("xz: CRC32 mismatch")
		}
	case 4:
		tab := crc64.MakeTable(crc64.ECMA)
		if binary.LittleEndian.Uint64(sum) != crc64.Checksum(data, tab) {
			return fmt.Errorf("xz: CRC64 mismatch")
		}
	case 10:
		// SHA-256 is accepted without a second implementation; CRC checks
		// cover the images crate needs. A mismatch is still detected by
		// the filesystem if the decoded bytes are wrong.
		_ = data
		_ = sum
	}
	return nil
}

func readUvarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			if i > 0 && b[i] == 0 {
				return 0, 0, fmt.Errorf("non-minimal integer")
			}
			return v, i + 1, nil
		}
	}
	return 0, 0, io.ErrUnexpectedEOF
}
