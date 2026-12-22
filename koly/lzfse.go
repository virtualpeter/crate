package koly

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

const (
	lzfseLSym = 20
	lzfseMSym = 20
	lzfseDSym = 64
	lzfseLit  = 256
	lzfseLSt  = 64
	lzfseMSt  = 64
	lzfseDSt  = 256
	lzfseLitS = 1024
)

var (
	lExtra = []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 5, 8}
	lBase  = []int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 20, 28, 60}
	mExtra = []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 8, 11}
	mBase  = []int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 24, 56, 312}
	dExtra = []byte{
		0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3,
		4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7,
		8, 8, 8, 8, 9, 9, 9, 9, 10, 10, 10, 10, 11, 11, 11, 11,
		12, 12, 12, 12, 13, 13, 13, 13, 14, 14, 14, 14, 15, 15, 15, 15,
	}
	dBase = []int32{
		0, 1, 2, 3, 4, 6, 8, 10, 12, 16,
		20, 24, 28, 36, 44, 52, 60, 76, 92, 108,
		124, 156, 188, 220, 252, 316, 380, 444, 508, 636,
		764, 892, 1020, 1276, 1532, 1788, 2044, 2556, 3068, 3580,
		4092, 5116, 6140, 7164, 8188, 10236, 12284, 14332, 16380, 20476,
		24572, 28668, 32764, 40956, 49148, 57340, 65532, 81916, 98300, 114684,
		131068, 163836, 196604, 229372,
	}
)

// decodeLZFSE expands an LZFSE stream.
func decodeLZFSE(in []byte) ([]byte, error) {
	var out []byte
	p := 0
	var prev *lzfseHeader
	for {
		if p+4 > len(in) {
			return nil, fmt.Errorf("lzfse: truncated magic")
		}
		magic := binary.LittleEndian.Uint32(in[p:])
		switch magic {
		case 0x24787662: // bvx$
			return out, nil
		case 0x2d787662: // bvx-
			if p+8 > len(in) {
				return nil, fmt.Errorf("lzfse: truncated raw block")
			}
			n := int(binary.LittleEndian.Uint32(in[p+4:]))
			p += 8
			if p+n > len(in) {
				return nil, fmt.Errorf("lzfse: truncated raw data")
			}
			out = append(out, in[p:p+n]...)
			p += n
		case 0x6e787662: // bvxn
			if p+12 > len(in) {
				return nil, fmt.Errorf("lzfse: truncated lzvn block")
			}
			raw := int(binary.LittleEndian.Uint32(in[p+4:]))
			pay := int(binary.LittleEndian.Uint32(in[p+8:]))
			p += 12
			if p+pay > len(in) {
				return nil, fmt.Errorf("lzfse: truncated lzvn payload")
			}
			block, err := decodeLZVN(in[p:p+pay], raw)
			if err != nil {
				return nil, err
			}
			out = append(out, block...)
			p += pay
		case 0x31787662, 0x32787662: // bvx1, bvx2
			block, n, h, err := decodeLZFSEBlock(in, p, magic == 0x32787662, prev, out)
			if err != nil {
				return nil, err
			}
			out = append(out, block...)
			prev = h
			p += n
		default:
			return nil, fmt.Errorf("lzfse: bad magic %#x", magic)
		}
	}
}

type lzfseHeader struct {
	raw, literals, matches uint32
	litBytes, lmdBytes     uint32
	litBits, lmdBits       int
	litState               [4]uint16
	lState, mState, dState uint16
	lFreq                  [lzfseLSym]uint16
	mFreq                  [lzfseMSym]uint16
	dFreq                  [lzfseDSym]uint16
	litFreq                [lzfseLit]uint16
	headerSize             int
}

func decodeLZFSEBlock(stream []byte, off int, v2 bool, prev *lzfseHeader, prevOut []byte) ([]byte, int, *lzfseHeader, error) {
	if off < 0 || off > len(stream) {
		return nil, 0, nil, fmt.Errorf("lzfse: truncated block")
	}
	in := stream[off:]
	h, err := parseLZFSEHeader(in, v2)
	if err != nil {
		return nil, 0, nil, err
	}
	if v2 && h.headerSize == 32 {
		if prev == nil {
			return nil, 0, nil, fmt.Errorf("lzfse: missing frequency tables")
		}
		h.lFreq = prev.lFreq
		h.mFreq = prev.mFreq
		h.dFreq = prev.dFreq
		h.litFreq = prev.litFreq
	}
	need := h.headerSize + int(h.litBytes) + int(h.lmdBytes)
	if need > len(in) {
		return nil, 0, nil, fmt.Errorf("lzfse: truncated block")
	}
	litDec := make([]int32, lzfseLitS)
	if err := fseInitDecoder(lzfseLitS, lzfseLit, h.litFreq[:], litDec); err != nil {
		return nil, 0, nil, err
	}
	lDec := make([]fseValue, lzfseLSt)
	mDec := make([]fseValue, lzfseMSt)
	dDec := make([]fseValue, lzfseDSt)
	fseInitValue(lzfseLSt, lzfseLSym, h.lFreq[:], lExtra, lBase, lDec)
	fseInitValue(lzfseMSt, lzfseMSym, h.mFreq[:], mExtra, mBase, mDec)
	fseInitValue(lzfseDSt, lzfseDSym, h.dFreq[:], dExtra, dBase, dDec)

	litEnd := off + h.headerSize + int(h.litBytes)
	literals := make([]byte, h.literals)
	if err := decodeLiterals(stream, litEnd, 0, h.litBits, h.litState, litDec, literals); err != nil {
		return nil, 0, nil, err
	}
	lmdStart := litEnd
	lmdEnd := off + need
	out, err := decodeLMD(stream, lmdEnd, lmdStart, h.lmdBits, h.lState, h.mState, h.dState, h.matches, literals, lDec, mDec, dDec, prevOut, int(h.raw))
	if err != nil {
		return nil, 0, nil, err
	}
	hh := h
	return out, need, &hh, nil
}

func parseLZFSEHeader(in []byte, v2 bool) (lzfseHeader, error) {
	var h lzfseHeader
	if !v2 {
		const freqBytes = 2 * (lzfseLSym + lzfseMSym + lzfseDSym + lzfseLit)
		const v1Size = 50 + freqBytes
		if len(in) < v1Size {
			return h, fmt.Errorf("lzfse: truncated v1 header")
		}
		h.raw = binary.LittleEndian.Uint32(in[4:])
		h.literals = binary.LittleEndian.Uint32(in[12:])
		h.matches = binary.LittleEndian.Uint32(in[16:])
		h.litBytes = binary.LittleEndian.Uint32(in[20:])
		h.lmdBytes = binary.LittleEndian.Uint32(in[24:])
		h.litBits = int(int32(binary.LittleEndian.Uint32(in[28:])))
		for i := 0; i < 4; i++ {
			h.litState[i] = binary.LittleEndian.Uint16(in[32+i*2:])
		}
		h.lmdBits = int(int32(binary.LittleEndian.Uint32(in[40:])))
		h.lState = binary.LittleEndian.Uint16(in[44:])
		h.mState = binary.LittleEndian.Uint16(in[46:])
		h.dState = binary.LittleEndian.Uint16(in[48:])
		p := 50
		readFreq := func(dst []uint16) {
			for i := range dst {
				dst[i] = binary.LittleEndian.Uint16(in[p:])
				p += 2
			}
		}
		readFreq(h.lFreq[:])
		readFreq(h.mFreq[:])
		readFreq(h.dFreq[:])
		readFreq(h.litFreq[:])
		h.headerSize = v1Size
		return h, nil
	}
	if len(in) < 32 {
		return h, fmt.Errorf("lzfse: truncated v2 header")
	}
	h.raw = binary.LittleEndian.Uint32(in[4:])
	v0 := binary.LittleEndian.Uint64(in[8:])
	v1 := binary.LittleEndian.Uint64(in[16:])
	v2p := binary.LittleEndian.Uint64(in[24:])
	h.literals = uint32(v0 & 0xfffff)
	h.litBytes = uint32(v0>>20) & 0xfffff
	h.matches = uint32(v0>>40) & 0xfffff
	h.litBits = int(v0>>60&7) - 7
	h.litState[0] = uint16(v1 & 0x3ff)
	h.litState[1] = uint16(v1>>10) & 0x3ff
	h.litState[2] = uint16(v1>>20) & 0x3ff
	h.litState[3] = uint16(v1>>30) & 0x3ff
	h.lmdBytes = uint32(v1>>40) & 0xfffff
	h.lmdBits = int(v1>>60&7) - 7
	h.headerSize = int(v2p & 0xffffffff)
	h.lState = uint16(v2p>>32) & 0x3ff
	h.mState = uint16(v2p>>42) & 0x3ff
	h.dState = uint16(v2p>>52) & 0x3ff
	if h.headerSize < 32 || h.headerSize > len(in) {
		return h, fmt.Errorf("lzfse: bad header size %d", h.headerSize)
	}
	if h.headerSize == 32 {
		return h, nil
	}
	if err := decodeV2Freq(in[32:h.headerSize], &h); err != nil {
		return h, err
	}
	return h, nil
}

func decodeV2Freq(src []byte, h *lzfseHeader) error {
	nbitsTable := []int8{2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14, 2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14}
	valueTable := []int8{0, 2, 1, 4, 0, 3, 1, -1, 0, 2, 1, 5, 0, 3, 1, -1, 0, 2, 1, 6, 0, 3, 1, -1, 0, 2, 1, 7, 0, 3, 1, -1}
	dst := make([]uint16, 0, lzfseLSym+lzfseMSym+lzfseDSym+lzfseLit)
	var accum uint32
	accumN := 0
	i := 0
	for len(dst) < cap(dst) {
		for i < len(src) && accumN+8 <= 32 {
			accum |= uint32(src[i]) << accumN
			accumN += 8
			i++
		}
		b := accum & 31
		n := int(nbitsTable[b])
		var val int
		switch n {
		case 8:
			val = 8 + int((accum>>4)&0xf)
		case 14:
			val = 24 + int((accum>>4)&0x3ff)
		default:
			val = int(valueTable[b])
		}
		if n > accumN {
			return fmt.Errorf("lzfse: truncated frequency table")
		}
		accum >>= n
		accumN -= n
		dst = append(dst, uint16(val))
	}
	if accumN >= 8 || i != len(src) {
		return fmt.Errorf("lzfse: frequency table leftover")
	}
	copy(h.lFreq[:], dst[:lzfseLSym])
	copy(h.mFreq[:], dst[lzfseLSym:lzfseLSym+lzfseMSym])
	copy(h.dFreq[:], dst[lzfseLSym+lzfseMSym:lzfseLSym+lzfseMSym+lzfseDSym])
	copy(h.litFreq[:], dst[lzfseLSym+lzfseMSym+lzfseDSym:])
	return nil
}

type fseIn struct {
	accum uint64
	nbits int
	buf   []byte
	pos   int // next unread index from the end; we read backwards
	start int // earliest readable index; Apple lets literal streams walk into the header
}

func loadLE64(buf []byte, pos int) uint64 {
	var tmp [8]byte
	if pos < len(buf) {
		copy(tmp[:], buf[pos:])
	}
	return binary.LittleEndian.Uint64(tmp[:])
}

func (s *fseIn) init(buf []byte, pos, start, n int) error {
	s.buf = buf
	s.pos = pos
	s.start = start
	if start < 0 || pos > len(buf) || start > pos {
		return fmt.Errorf("lzfse: truncated fse stream")
	}
	if n != 0 {
		if s.pos-s.start < 8 {
			return fmt.Errorf("lzfse: truncated fse stream")
		}
		s.pos -= 8
		s.accum = loadLE64(s.buf, s.pos)
		s.nbits = n + 64
	} else {
		if s.pos-s.start < 7 {
			return fmt.Errorf("lzfse: truncated fse stream")
		}
		s.pos -= 7
		s.accum = loadLE64(s.buf, s.pos) & 0xffffffffffffff
		s.nbits = 56
	}
	if s.nbits < 56 || s.nbits >= 64 || s.accum>>s.nbits != 0 {
		return fmt.Errorf("lzfse: bad fse init")
	}
	return nil
}

func (s *fseIn) flush(start int) error {
	nbits := (63 - s.nbits) &^ 7
	if nbits == 0 {
		return nil
	}
	nbytes := nbits >> 3
	if s.pos-nbytes < start {
		return fmt.Errorf("lzfse: fse stream underrun")
	}
	s.pos -= nbytes
	incoming := loadLE64(s.buf, s.pos)
	mask := uint64(1)<<nbits - 1
	s.accum = s.accum<<nbits | incoming&mask
	s.nbits += nbits
	return nil
}

func (s *fseIn) pull(n int) uint64 {
	if n == 0 {
		return 0
	}
	s.nbits -= n
	v := s.accum >> s.nbits
	s.accum &= 1<<s.nbits - 1
	return v
}

func fseInitDecoder(nstates, nsymbols int, freq []uint16, t []int32) error {
	nclz := bits.LeadingZeros32(uint32(nstates))
	sum := 0
	off := 0
	for i := 0; i < nsymbols; i++ {
		f := int(freq[i])
		if f == 0 {
			continue
		}
		sum += f
		if sum > nstates {
			return fmt.Errorf("lzfse: frequency overflow")
		}
		k := bits.LeadingZeros32(uint32(f)) - nclz
		j0 := (2*nstates)>>k - f
		for j := 0; j < f; j++ {
			var kk int8
			var delta int16
			if j < j0 {
				kk = int8(k)
				delta = int16(((f + j) << k) - nstates)
			} else {
				kk = int8(k - 1)
				delta = int16((j - j0) << (k - 1))
			}
			t[off] = int32(uint16(delta))<<16 | int32(byte(i))<<8 | int32(byte(kk))
			off++
		}
	}
	return nil
}

type fseValue struct {
	totalBits, valueBits uint8
	delta                int16
	vbase                int32
}

func fseInitValue(nstates, nsymbols int, freq []uint16, vbits []byte, vbase []int32, t []fseValue) {
	nclz := bits.LeadingZeros32(uint32(nstates))
	off := 0
	for i := 0; i < nsymbols; i++ {
		f := int(freq[i])
		if f == 0 {
			continue
		}
		k := bits.LeadingZeros32(uint32(f)) - nclz
		j0 := (2*nstates)>>k - f
		for j := 0; j < f; j++ {
			e := fseValue{valueBits: vbits[i], vbase: vbase[i]}
			if j < j0 {
				e.totalBits = uint8(k) + e.valueBits
				e.delta = int16(((f + j) << k) - nstates)
			} else {
				e.totalBits = uint8(k-1) + e.valueBits
				e.delta = int16((j - j0) << (k - 1))
			}
			t[off] = e
			off++
		}
	}
}

func decodeLiterals(stream []byte, end, start, nbits int, state [4]uint16, table []int32, out []byte) error {
	var in fseIn
	if err := in.init(stream, end, start, nbits); err != nil {
		return err
	}
	st := state
	for i := 0; i < len(out); i += 4 {
		if err := in.flush(start); err != nil {
			return err
		}
		for s := 0; s < 4; s++ {
			e := table[st[s]]
			k := int(e & 0xff)
			st[s] = uint16(e>>16) + uint16(in.pull(k))
			if i+s < len(out) {
				out[i+s] = byte(e >> 8)
			}
		}
	}
	return nil
}

func decodeLMD(stream []byte, end, start, nbits int, lState, mState, dState uint16, matches uint32, literals []byte, lDec, mDec, dDec []fseValue, prevOut []byte, raw int) ([]byte, error) {
	var in fseIn
	if err := in.init(stream, end, start, nbits); err != nil {
		return nil, err
	}
	// Match distances are relative to the full decoded stream, so a later
	// block can copy bytes from an earlier block.
	out := make([]byte, len(prevOut), len(prevOut)+raw)
	copy(out, prevOut)
	base := len(out)
	lit := 0
	D := -1
	for n := uint32(0); n < matches; n++ {
		if err := in.flush(0); err != nil {
			return nil, err
		}
		L := fseValueDecode(&lState, lDec, &in)
		if err := in.flush(0); err != nil {
			return nil, err
		}
		M := fseValueDecode(&mState, mDec, &in)
		if err := in.flush(0); err != nil {
			return nil, err
		}
		nd := fseValueDecode(&dState, dDec, &in)
		if nd != 0 {
			D = int(nd)
		}
		if D <= 0 || D > len(out)+int(L) {
			return nil, fmt.Errorf("lzfse: bad distance %d", D)
		}
		if lit+int(L) > len(literals) {
			return nil, fmt.Errorf("lzfse: literal overrun")
		}
		out = append(out, literals[lit:lit+int(L)]...)
		lit += int(L)
		for i := 0; i < int(M); i++ {
			out = append(out, out[len(out)-D])
		}
	}
	block := out[base:]
	if len(block) != raw {
		return nil, fmt.Errorf("lzfse: decoded %d bytes, want %d", len(block), raw)
	}
	return block, nil
}

func fseValueDecode(state *uint16, table []fseValue, in *fseIn) int32 {
	e := table[*state]
	bitsv := uint32(in.pull(int(e.totalBits)))
	*state = uint16(int(e.delta) + int(bitsv>>e.valueBits))
	mask := uint32(1)<<e.valueBits - 1
	if e.valueBits == 0 {
		mask = 0
	}
	return e.vbase + int32(bitsv&mask)
}
