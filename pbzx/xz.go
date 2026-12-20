package pbzx

import (
	"encoding/binary"
	"hash/crc32"
)

// Every pbzx chunk is a complete .xz file with one block, no integrity check
// and a single LZMA2 filter, exactly as pkgbuild writes it. The layout never
// varies, so both headers are constants. Reference: xz-file-format.txt in XZ
// Utils. All multi-byte .xz integers are little-endian, and every CRC is
// CRC-32/IEEE.
//
//	stream header  12 bytes  magic, flags, CRC32 of the flags
//	block header   12 bytes  filter chain, CRC32
//	LZMA2 data               ending with the 0x00 end marker
//	block padding  0-3 bytes to a multiple of 4
//	index                    one record, padding, CRC32
//	stream footer  12 bytes  CRC32, index size, flags, "YZ"
const (
	dictSize = 8 << 20 // the LZMA2 dictionary, as in pkgbuild and xz -6
	// dictProp encodes dictSize in the block header: the dictionary is
	// (2 | prop&1) << (prop/2 + 11) bytes, so 22 means 2 << 22 = 8 MiB.
	dictProp = 22
)

var (
	// streamHeader is the magic FD "7zXZ" 00, the stream flags 00 00 (check
	// type None), and the CRC32 of those two flag bytes.
	streamHeader = func() []byte {
		h := []byte{0xFD, '7', 'z', 'X', 'Z', 0x00, 0x00, 0x00}
		return binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h[6:8]))
	}()
	// blockHeader is: header size (0x02 means (2+1)*4 = 12 bytes), block
	// flags 0x00 (one filter, no compressed or uncompressed size fields),
	// filter ID 0x21 (LZMA2), property size 1, the dictionary property,
	// three bytes of zero padding and the CRC32 of everything before it.
	blockHeader = func() []byte {
		h := []byte{0x02, 0x00, 0x21, 0x01, dictProp, 0x00, 0x00, 0x00}
		return binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h))
	}()
)

// appendVLI appends v as an .xz variable-length integer: seven bits per
// byte, least significant group first, with the top bit set on every byte
// except the last.
func appendVLI(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// pad4 appends zero bytes until len(b)-from is a multiple of four.
func pad4(b []byte, from int) []byte {
	for (len(b)-from)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// compressXZ appends src to dst as a complete .xz file and returns the
// extended slice. The encoder must not be used by two goroutines at once.
func compressXZ(e *encoder, dst, src []byte) []byte {
	dst = append(dst, streamHeader...)
	dst = append(dst, blockHeader...)
	blockStart := len(dst)
	dst = e.encodeLZMA2(dst, src)
	compressed := len(dst) - blockStart
	// Block padding is counted from the start of the block header, whose
	// length is already a multiple of four.
	dst = pad4(dst, blockStart)

	// The index: indicator 0x00, the number of records, then per record the
	// unpadded block size (header plus data, without padding) and the
	// uncompressed size; padding to four bytes, and its CRC32.
	indexStart := len(dst)
	dst = append(dst, 0x00)
	dst = appendVLI(dst, 1)
	dst = appendVLI(dst, uint64(len(blockHeader)+compressed))
	dst = appendVLI(dst, uint64(len(src)))
	dst = pad4(dst, indexStart)
	dst = binary.LittleEndian.AppendUint32(dst, crc32.ChecksumIEEE(dst[indexStart:]))
	indexSize := len(dst) - indexStart

	// The footer: CRC32 of the next six bytes, the "backward size" (index
	// size / 4 - 1), the same stream flags as the header, and the magic "YZ".
	footer := binary.LittleEndian.AppendUint32(nil, uint32(indexSize/4-1))
	footer = append(footer, 0x00, 0x00)
	dst = binary.LittleEndian.AppendUint32(dst, crc32.ChecksumIEEE(footer))
	dst = append(dst, footer...)
	return append(dst, 'Y', 'Z')
}
