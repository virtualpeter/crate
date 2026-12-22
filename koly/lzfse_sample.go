package koly

import (
	"encoding/binary"
	"math/bits"
)

const (
	lzfseMaxLiterals = 40000
	lzfseMaxL        = 315
)

// lzfseCompressed emits a real bvx2 stream for generated images.
func lzfseCompressed(in []byte) []byte {
	var out []byte
	for len(in) > 0 {
		n := len(in)
		if n > lzfseMaxLiterals {
			n = lzfseMaxLiterals
		}
		out = append(out, encodeLZFSEBlock(in[:n])...)
		in = in[n:]
	}
	return append(out, 'b', 'v', 'x', '$')
}

// encodeLZFSECopyPrev emits a block whose output is copied from the previous block.
func encodeLZFSECopyPrev(prev, n int) []byte {
	literals := []byte{0, 0, 0, 0}
	matches := []struct{ L, M, D int32 }{{L: 0, M: int32(n), D: int32(prev)}}
	return encodeLZFSEMatches(literals, matches, n)
}

func encodeLZFSEBlock(in []byte) []byte {
	literals := append([]byte{}, in...)
	for len(literals)&3 != 0 {
		literals = append(literals, 0)
	}
	type match struct{ L, M, D int32 }
	var matches []match
	remain := int32(len(in))
	for remain > 0 {
		L := remain
		if L > lzfseMaxL {
			L = lzfseMaxL
		}
		matches = append(matches, match{L: L, M: 0, D: 1})
		remain -= L
	}
	if len(matches) == 0 {
		matches = append(matches, match{L: 0, M: 0, D: 1})
	}
	plain := make([]struct{ L, M, D int32 }, len(matches))
	for i, m := range matches {
		plain[i] = struct{ L, M, D int32 }{m.L, m.M, m.D}
	}
	return encodeLZFSEMatches(literals, plain, len(in))
}

func encodeLZFSEMatches(literals []byte, matches []struct{ L, M, D int32 }, raw int) []byte {
	var lOcc [lzfseLSym]uint32
	var mOcc [lzfseMSym]uint32
	var dOcc [lzfseDSym]uint32
	var litOcc [lzfseLit]uint32
	dPrev := int32(0)
	dEnc := make([]int32, len(matches))
	for i, m := range matches {
		ls, _, _ := lzfseSymbol(m.L, lExtra, lBase)
		ms, _, _ := lzfseSymbol(m.M, mExtra, mBase)
		d := m.D
		if d == dPrev {
			d = 0
		} else {
			dPrev = m.D
		}
		dEnc[i] = d
		ds, _, _ := lzfseSymbol(d, dExtra, dBase)
		lOcc[ls]++
		mOcc[ms]++
		dOcc[ds]++
	}
	for _, b := range literals {
		litOcc[b]++
	}
	lFreq := fseNormalize(lzfseLSt, lzfseLSym, lOcc[:])
	mFreq := fseNormalize(lzfseMSt, lzfseMSym, mOcc[:])
	dFreq := fseNormalize(lzfseDSt, lzfseDSym, dOcc[:])
	litFreq := fseNormalize(lzfseLitS, lzfseLit, litOcc[:])

	freq := encodeV2Freq(lFreq, mFreq, dFreq, litFreq)
	headerSize := 32 + len(freq)

	litEnc := fseInitEncoder(lzfseLitS, lzfseLit, litFreq)
	var litOut fseOut
	var st [4]uint16
	for i := len(literals); i > 0; {
		i -= 4
		fseEncode(&st[3], litEnc, &litOut, literals[i+3])
		fseEncode(&st[2], litEnc, &litOut, literals[i+2])
		fseEncode(&st[1], litEnc, &litOut, literals[i+1])
		fseEncode(&st[0], litEnc, &litOut, literals[i+0])
		litOut.flush()
	}
	litOut.finish()

	lEnc := fseInitEncoder(lzfseLSt, lzfseLSym, lFreq)
	mEnc := fseInitEncoder(lzfseMSt, lzfseMSym, mFreq)
	dEncTab := fseInitEncoder(lzfseDSt, lzfseDSym, dFreq)
	var lmdOut fseOut
	lmdOut.buf = append(lmdOut.buf, make([]byte, 8)...)
	var lState, mState, dState uint16
	for i := len(matches) - 1; i >= 0; i-- {
		ds, dn, db := lzfseSymbol(dEnc[i], dExtra, dBase)
		lmdOut.push(dn, uint64(db))
		fseEncode(&dState, dEncTab, &lmdOut, byte(ds))
		ms, mn, mb := lzfseSymbol(matches[i].M, mExtra, mBase)
		lmdOut.push(mn, uint64(mb))
		fseEncode(&mState, mEnc, &lmdOut, byte(ms))
		ls, ln, lb := lzfseSymbol(matches[i].L, lExtra, lBase)
		lmdOut.push(ln, uint64(lb))
		fseEncode(&lState, lEnc, &lmdOut, byte(ls))
		lmdOut.flush()
	}
	lmdOut.finish()

	out := make([]byte, headerSize)
	copy(out, "bvx2")
	binary.LittleEndian.PutUint32(out[4:], uint32(raw))
	v0 := uint64(len(literals)) | uint64(len(litOut.buf))<<20 | uint64(len(matches))<<40 | uint64(7+litOut.nbits)<<60
	v1 := uint64(st[0]) | uint64(st[1])<<10 | uint64(st[2])<<20 | uint64(st[3])<<30 | uint64(len(lmdOut.buf))<<40 | uint64(7+lmdOut.nbits)<<60
	v2 := uint64(headerSize) | uint64(lState)<<32 | uint64(mState)<<42 | uint64(dState)<<52
	binary.LittleEndian.PutUint64(out[8:], v0)
	binary.LittleEndian.PutUint64(out[16:], v1)
	binary.LittleEndian.PutUint64(out[24:], v2)
	copy(out[32:], freq)
	out = append(out, litOut.buf...)
	out = append(out, lmdOut.buf...)
	return out
}

func lzfseSymbol(v int32, extra []byte, base []int32) (sym, nbits int, bitsv int32) {
	for i := len(base) - 1; i >= 0; i-- {
		if v >= base[i] {
			return i, int(extra[i]), v - base[i]
		}
	}
	return 0, int(extra[0]), v - base[0]
}

func encodeV2Freq(tables ...[]uint16) []byte {
	var accum uint32
	accumN := 0
	var dst []byte
	for _, table := range tables {
		for _, value := range table {
			bitsv, n := encodeFreqValue(int(value))
			accum |= bitsv << accumN
			accumN += n
			for accumN >= 8 {
				dst = append(dst, byte(accum))
				accum >>= 8
				accumN -= 8
			}
		}
	}
	if accumN > 0 {
		dst = append(dst, byte(accum))
	}
	return dst
}

func encodeFreqValue(value int) (uint32, int) {
	switch value {
	case 0:
		return 0, 2
	case 1:
		return 2, 2
	case 2:
		return 1, 3
	case 3:
		return 5, 3
	case 4:
		return 3, 5
	case 5:
		return 11, 5
	case 6:
		return 19, 5
	case 7:
		return 27, 5
	}
	if value < 24 {
		return uint32(7 + ((value - 8) << 4)), 8
	}
	return uint32(((value - 24) << 4) + 15), 14
}

func fseNormalize(nstates, nsymbols int, occ []uint32) []uint16 {
	freq := make([]uint16, nsymbols)
	var sCount uint32
	for _, c := range occ {
		sCount += c
	}
	remaining := nstates
	maxFreq, maxSym := 0, 0
	shift := bits.LeadingZeros32(uint32(nstates)) - 1
	var step uint32
	if sCount != 0 {
		step = (1 << 31) / sCount
	}
	for i := 0; i < nsymbols; i++ {
		f := int((((uint64(occ[i]) * uint64(step)) >> uint(shift)) + 1) >> 1)
		if f == 0 && occ[i] != 0 {
			f = 1
		}
		freq[i] = uint16(f)
		remaining -= f
		if f > maxFreq {
			maxFreq = f
			maxSym = i
		}
	}
	if -remaining < (maxFreq >> 2) {
		freq[maxSym] = uint16(int(freq[maxSym]) + remaining)
	} else {
		fseAdjustFreqs(freq, -remaining)
	}
	return freq
}

func fseAdjustFreqs(freq []uint16, overrun int) {
	for shift := 3; overrun != 0 && shift >= 0; shift-- {
		for sym := 0; sym < len(freq); sym++ {
			if freq[sym] > 1 {
				n := int(freq[sym]-1) >> uint(shift)
				if n > overrun {
					n = overrun
				}
				freq[sym] -= uint16(n)
				overrun -= n
				if overrun == 0 {
					return
				}
			}
		}
	}
}

type fseEnc struct {
	s0, k, delta0, delta1 int16
}

func fseInitEncoder(nstates, nsymbols int, freq []uint16) []fseEnc {
	t := make([]fseEnc, nsymbols)
	nclz := bits.LeadingZeros32(uint32(nstates))
	off := 0
	for i := 0; i < nsymbols; i++ {
		f := int(freq[i])
		if f == 0 {
			continue
		}
		k := bits.LeadingZeros32(uint32(f)) - nclz
		delta1 := 0
		if k > 0 {
			delta1 = off - f + (nstates >> (k - 1))
		}
		t[i] = fseEnc{
			s0:     int16((f << k) - nstates),
			k:      int16(k),
			delta0: int16(off - f + (nstates >> k)),
			delta1: int16(delta1),
		}
		off += f
	}
	return t
}

type fseOut struct {
	accum uint64
	nbits int
	buf   []byte
}

func (s *fseOut) flush() {
	nbits := s.nbits &^ 7
	if nbits == 0 {
		return
	}
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], s.accum)
	s.buf = append(s.buf, tmp[:nbits>>3]...)
	s.accum >>= nbits
	s.nbits -= nbits
}

func (s *fseOut) finish() {
	nbits := (s.nbits + 7) &^ 7
	if nbits > 0 {
		var tmp [8]byte
		binary.LittleEndian.PutUint64(tmp[:], s.accum)
		s.buf = append(s.buf, tmp[:nbits>>3]...)
	}
	s.accum = 0
	s.nbits -= nbits
}

func (s *fseOut) push(n int, b uint64) {
	if n == 0 {
		return
	}
	s.accum |= b << s.nbits
	s.nbits += n
}

func fseEncode(state *uint16, table []fseEnc, out *fseOut, symbol byte) {
	e := table[symbol]
	s := int(*state)
	nbits := int(e.k)
	delta := e.delta0
	if s < int(e.s0) {
		nbits = int(e.k) - 1
		delta = e.delta1
	}
	var b uint64
	if nbits > 0 {
		b = uint64(s) & (1<<nbits - 1)
	}
	out.push(nbits, b)
	*state = uint16(int(delta) + (s >> nbits))
}
