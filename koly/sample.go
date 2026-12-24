package koly

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
)

const genBlock = 4096

// SampleImage wraps a generated HFS+ or APFS disk as a zlib UDIF image.
func SampleImage(fs string) []byte {
	if fs == "apfs" {
		return wrapUDIF(SampleAPFSDisk(), chunkZlib)
	}
	return wrapUDIF(SampleHFSDisk(), chunkZlib)
}

// SampleMultiImage is SampleImage with a second .app bundle on the volume.
func SampleMultiImage(fs string) []byte {
	if fs == "apfs" {
		return wrapUDIF(sampleAPFSDisk(true), chunkZlib)
	}
	return wrapUDIF(sampleHFSDisk(true), chunkZlib)
}

func wrapUDIF(disk []byte, kind uint32) []byte {
	if len(disk)%sectorSize != 0 {
		panic("disk size")
	}
	sectors := uint64(len(disk) / sectorSize)
	stored := encodeChunk(kind, disk)
	mish := make([]byte, mishHeader+2*mishRun)
	copy(mish, "mish")
	binary.BigEndian.PutUint32(mish[4:], 1)
	binary.BigEndian.PutUint64(mish[16:], sectors)
	binary.BigEndian.PutUint32(mish[200:], 2)
	putRun := func(i int, k uint32, first, count, off, length uint64) {
		r := mish[mishHeader+i*mishRun:]
		binary.BigEndian.PutUint32(r[0:], k)
		binary.BigEndian.PutUint64(r[8:], first)
		binary.BigEndian.PutUint64(r[16:], count)
		binary.BigEndian.PutUint64(r[24:], off)
		binary.BigEndian.PutUint64(r[32:], length)
	}
	putRun(0, kind, 0, sectors, 0, uint64(len(stored)))
	putRun(1, chunkEnd, sectors, 0, uint64(len(stored)), 0)
	return finishUDIF(stored, mish, sectors)
}

func wrapUDIFRuns(disk []byte, kind uint32, runSectors uint64) []byte {
	if len(disk)%sectorSize != 0 {
		panic("disk size")
	}
	if runSectors == 0 {
		panic("run sectors")
	}
	sectors := uint64(len(disk) / sectorSize)
	var stored []byte
	type rec struct{ first, count, off, length uint64 }
	var recs []rec
	for first := uint64(0); first < sectors; first += runSectors {
		count := runSectors
		if first+count > sectors {
			count = sectors - first
		}
		chunk := disk[first*sectorSize : (first+count)*sectorSize]
		enc := encodeChunk(kind, chunk)
		recs = append(recs, rec{first, count, uint64(len(stored)), uint64(len(enc))})
		stored = append(stored, enc...)
	}
	mish := make([]byte, mishHeader+(len(recs)+1)*mishRun)
	copy(mish, "mish")
	binary.BigEndian.PutUint32(mish[4:], 1)
	binary.BigEndian.PutUint64(mish[16:], sectors)
	binary.BigEndian.PutUint32(mish[200:], uint32(len(recs)+1))
	putRun := func(i int, k uint32, first, count, off, length uint64) {
		r := mish[mishHeader+i*mishRun:]
		binary.BigEndian.PutUint32(r[0:], k)
		binary.BigEndian.PutUint64(r[8:], first)
		binary.BigEndian.PutUint64(r[16:], count)
		binary.BigEndian.PutUint64(r[24:], off)
		binary.BigEndian.PutUint64(r[32:], length)
	}
	for i, rec := range recs {
		putRun(i, kind, rec.first, rec.count, rec.off, rec.length)
	}
	putRun(len(recs), chunkEnd, sectors, 0, uint64(len(stored)), 0)
	return finishUDIF(stored, mish, sectors)
}

func finishUDIF(stored, mish []byte, sectors uint64) []byte {

	xml := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>resource-fork</key><dict><key>blkx</key><array><dict>
<key>Name</key><string>disk image</string>
<key>Data</key><data>` + base64.StdEncoding.EncodeToString(mish) + `</data>
</dict></array></dict></dict></plist>`

	out := append([]byte{}, stored...)
	xmlOff := uint64(len(out))
	out = append(out, xml...)
	trailer := make([]byte, kolySize)
	copy(trailer, "koly")
	binary.BigEndian.PutUint32(trailer[4:], 4)
	binary.BigEndian.PutUint32(trailer[8:], 512)
	binary.BigEndian.PutUint64(trailer[24:], 0)
	binary.BigEndian.PutUint64(trailer[32:], uint64(len(stored)))
	binary.BigEndian.PutUint64(trailer[216:], xmlOff)
	binary.BigEndian.PutUint64(trailer[224:], uint64(len(xml)))
	binary.BigEndian.PutUint64(trailer[492:], sectors)
	return append(out, trailer...)
}

func encodeChunk(kind uint32, disk []byte) []byte {
	switch kind {
	case chunkRaw:
		return append([]byte{}, disk...)
	case chunkZlib:
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		_, _ = w.Write(disk)
		_ = w.Close()
		return buf.Bytes()
	case chunkADC:
		return adcLiterals(disk)
	case chunkLZFSE:
		return lzfseCompressed(disk)
	case chunkLZMA:
		return xzUncompressed(disk)
	default:
		panic("kind")
	}
}

func adcLiterals(in []byte) []byte {
	var out []byte
	for len(in) > 0 {
		n := len(in)
		if n > 128 {
			n = 128
		}
		out = append(out, byte(0x80|(n-1)))
		out = append(out, in[:n]...)
		in = in[n:]
	}
	return out
}

func lzfseRaw(in []byte) []byte {
	out := []byte{'b', 'v', 'x', '-'}
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(len(in)))
	out = append(out, sz[:]...)
	out = append(out, in...)
	return append(out, 'b', 'v', 'x', '$')
}

func xzUncompressed(in []byte) []byte {
	var lz []byte
	rest := in
	first := true
	for len(rest) > 0 {
		n := len(rest)
		if n > 65536 {
			n = 65536
		}
		ctrl := byte(2)
		if first {
			ctrl = 1
			first = false
		}
		lz = append(lz, ctrl, byte((n-1)>>8), byte(n-1))
		lz = append(lz, rest[:n]...)
		rest = rest[n:]
	}
	lz = append(lz, 0)

	hdrBody := []byte{0xc0}
	hdrBody = appendUvarint(hdrBody, uint64(len(lz)))
	hdrBody = appendUvarint(hdrBody, uint64(len(in)))
	hdrBody = append(hdrBody, 0x21, 0x01, 0x00)
	for (1+len(hdrBody)+4)%4 != 0 {
		hdrBody = append(hdrBody, 0)
	}
	hsize := 1 + len(hdrBody) + 4
	blockHdr := make([]byte, hsize)
	blockHdr[0] = byte(hsize/4 - 1)
	copy(blockHdr[1:], hdrBody)
	binary.LittleEndian.PutUint32(blockHdr[hsize-4:], crc32.ChecksumIEEE(blockHdr[:hsize-4]))

	block := append([]byte{}, blockHdr...)
	block = append(block, lz...)
	for len(block)%4 != 0 {
		block = append(block, 0)
	}
	check := make([]byte, 4)
	binary.LittleEndian.PutUint32(check, crc32.ChecksumIEEE(in))
	block = append(block, check...)

	unpadded := uint64(len(blockHdr) + len(lz))
	var index []byte
	index = append(index, 0)
	index = appendUvarint(index, 1)
	index = appendUvarint(index, unpadded)
	index = appendUvarint(index, uint64(len(in)))
	for len(index)%4 != 0 {
		index = append(index, 0)
	}
	icrc := make([]byte, 4)
	binary.LittleEndian.PutUint32(icrc, crc32.ChecksumIEEE(index))
	index = append(index, icrc...)

	streamHdr := []byte{0xFD, '7', 'z', 'X', 'Z', 0, 0, 1, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(streamHdr[8:], crc32.ChecksumIEEE(streamHdr[6:8]))

	footer := make([]byte, 12)
	binary.LittleEndian.PutUint32(footer[4:], uint32(len(index)/4-1))
	footer[8] = 0
	footer[9] = 1
	footer[10] = 'Y'
	footer[11] = 'Z'
	binary.LittleEndian.PutUint32(footer[0:], crc32.ChecksumIEEE(footer[4:10]))

	out := append([]byte{}, streamHdr...)
	out = append(out, block...)
	out = append(out, index...)
	return append(out, footer...)
}

func appendUvarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}
