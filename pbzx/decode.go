package pbzx

// Decoder for pbzx, xz and LZMA2. It is written from the format
// descriptions rather than from the encoder, shares no code with it, and
// checks the rules a strict decoder enforces: CRCs, chunk and state-reset
// rules, the dictionary limit, and that every range-coded chunk ends exactly
// where it says.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
)

// DecodeChunk expands one pbzx chunk. stored == uncompressed means the
// payload is raw; otherwise stored is an xz stream of uncompressed bytes.
func DecodeChunk(stored []byte, uncompressed uint64) ([]byte, error) {
	if uint64(len(stored)) == uncompressed {
		out := make([]byte, len(stored))
		copy(out, stored)
		return out, nil
	}
	if uint64(len(stored)) > uncompressed {
		return nil, errors.New("pbzx: stored size exceeds uncompressed size")
	}
	out, err := decodeXZ(stored)
	if err != nil {
		return nil, err
	}
	if uint64(len(out)) != uncompressed {
		return nil, fmt.Errorf("pbzx: decoded %d bytes, header says %d", len(out), uncompressed)
	}
	return out, nil
}

// decodePbzx decodes a pbzx container and returns the payload and the kind
// of each chunk, "xz" or "raw".
func decodePbzx(b []byte) (out []byte, kinds []string, err error) {
	if len(b) < 12 || string(b[:4]) != "pbzx" {
		return nil, nil, errors.New("bad pbzx magic")
	}
	chunk := binary.BigEndian.Uint64(b[4:])
	b = b[12:]
	for len(b) > 0 {
		if len(b) < 16 {
			return nil, nil, errors.New("truncated chunk header")
		}
		unc := binary.BigEndian.Uint64(b)
		stored := binary.BigEndian.Uint64(b[8:])
		b = b[16:]
		if uint64(len(b)) < stored {
			return nil, nil, errors.New("truncated chunk")
		}
		if unc > chunk {
			return nil, nil, fmt.Errorf("chunk of %d exceeds chunk size %d", unc, chunk)
		}
		if len(b) > int(stored) && unc != chunk {
			return nil, nil, errors.New("short chunk before the end")
		}
		data := b[:stored]
		b = b[stored:]
		if stored == unc {
			kinds = append(kinds, "raw")
			out = append(out, data...)
			continue
		}
		if stored > unc {
			return nil, nil, errors.New("stored size exceeds uncompressed size")
		}
		kinds = append(kinds, "xz")
		d, err := decodeXZ(data)
		if err != nil {
			return nil, nil, fmt.Errorf("chunk %d: %w", len(kinds)-1, err)
		}
		if uint64(len(d)) != unc {
			return nil, nil, fmt.Errorf("chunk %d: decoded %d bytes, header says %d", len(kinds)-1, len(d), unc)
		}
		out = append(out, d...)
	}
	return out, kinds, nil
}

func readVLI(b []byte) (v uint64, n int, err error) {
	for i := 0; i < 9 && i < len(b); i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			if i > 0 && b[i] == 0 {
				return 0, 0, errors.New("non-minimal VLI")
			}
			return v, i + 1, nil
		}
	}
	return 0, 0, errors.New("bad VLI")
}

// DecodeXZ expands a single-stream, single-block .xz file with no check.
func DecodeXZ(b []byte) ([]byte, error) {
	return decodeXZ(b)
}

// decodeXZ decodes a single-stream, single-block .xz file with no check.
func decodeXZ(b []byte) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("malformed input: %v", r)
		}
	}()
	if len(b) < 12+12+12 || !bytes.Equal(b[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
		return nil, errors.New("bad xz header")
	}
	if b[6] != 0 || b[7] != 0 {
		return nil, errors.New("stream flags are not check=none")
	}
	if binary.LittleEndian.Uint32(b[8:]) != crc32.ChecksumIEEE(b[6:8]) {
		return nil, errors.New("stream header CRC")
	}
	if len(b)%4 != 0 {
		return nil, errors.New("stream length is not a multiple of 4")
	}
	p := 12
	if p >= len(b) {
		return nil, errors.New("truncated block header")
	}
	hsize := (int(b[p]) + 1) * 4
	if hsize < 8 || p+hsize > len(b) {
		return nil, errors.New("bad block header size")
	}
	hdr := b[p : p+hsize]
	if binary.LittleEndian.Uint32(hdr[hsize-4:]) != crc32.ChecksumIEEE(hdr[:hsize-4]) {
		return nil, errors.New("block header CRC")
	}
	flags := hdr[1]
	if flags&0x3c != 0 {
		return nil, errors.New("reserved block flags")
	}
	if int(flags&3)+1 != 1 {
		return nil, errors.New("unexpected filter chain")
	}
	hp := 2
	var compSize, uncompSize uint64
	var k int
	haveComp, haveUncomp := flags&0x40 != 0, flags&0x80 != 0
	if haveComp {
		compSize, k, err = readVLI(hdr[hp : hsize-4])
		if err != nil {
			return nil, err
		}
		hp += k
	}
	if haveUncomp {
		uncompSize, k, err = readVLI(hdr[hp : hsize-4])
		if err != nil {
			return nil, err
		}
		hp += k
	}
	id, k, err := readVLI(hdr[hp : hsize-4])
	if err != nil {
		return nil, err
	}
	hp += k
	if id != 0x21 {
		return nil, errors.New("filter is not LZMA2")
	}
	propsSize, k, err := readVLI(hdr[hp : hsize-4])
	if err != nil {
		return nil, err
	}
	hp += k
	if propsSize != 1 || hp >= hsize-4 {
		return nil, errors.New("bad LZMA2 properties")
	}
	dictProp := hdr[hp]
	hp++
	if dictProp > 40 {
		return nil, errors.New("unexpected filter chain")
	}
	for _, c := range hdr[hp : hsize-4] {
		if c != 0 {
			return nil, errors.New("block header padding")
		}
	}
	dict := (2 | uint64(dictProp&1)) << (dictProp/2 + 11)
	blockStart := p
	p += hsize

	out, n, err := decodeLZMA2(b[p:], dict)
	if err != nil {
		return nil, err
	}
	if haveComp && compSize != uint64(n) {
		return nil, errors.New("compressed size mismatch")
	}
	if haveUncomp && uncompSize != uint64(len(out)) {
		return nil, errors.New("uncompressed size mismatch")
	}
	p += n
	for (p-blockStart)%4 != 0 {
		if p >= len(b) || b[p] != 0 {
			return nil, errors.New("block padding")
		}
		p++
	}

	// Index.
	indexStart := p
	if b[p] != 0 {
		return nil, errors.New("missing index indicator")
	}
	p++
	count, k, err := readVLI(b[p:])
	if err != nil || count != 1 {
		return nil, errors.New("index must hold one record")
	}
	p += k
	unpadded, k, err := readVLI(b[p:])
	if err != nil {
		return nil, err
	}
	p += k
	usize, k, err := readVLI(b[p:])
	if err != nil {
		return nil, err
	}
	p += k
	if unpadded != uint64(hsize+n) || usize != uint64(len(out)) {
		return nil, fmt.Errorf("index says %d/%d, block is %d/%d", unpadded, usize, hsize+n, len(out))
	}
	for (p-indexStart)%4 != 0 {
		if b[p] != 0 {
			return nil, errors.New("index padding")
		}
		p++
	}
	if binary.LittleEndian.Uint32(b[p:]) != crc32.ChecksumIEEE(b[indexStart:p]) {
		return nil, errors.New("index CRC")
	}
	p += 4
	indexSize := p - indexStart

	// Footer.
	if len(b)-p != 12 {
		return nil, fmt.Errorf("%d bytes where a 12-byte footer should be", len(b)-p)
	}
	f := b[p:]
	if binary.LittleEndian.Uint32(f) != crc32.ChecksumIEEE(f[4:10]) {
		return nil, errors.New("footer CRC")
	}
	if int(binary.LittleEndian.Uint32(f[4:])+1)*4 != indexSize {
		return nil, errors.New("backward size")
	}
	if f[8] != 0 || f[9] != 0 || f[10] != 'Y' || f[11] != 'Z' {
		return nil, errors.New("footer flags or magic")
	}
	return out, nil
}

// decodeLZMA2 decodes chunks up to the end marker and returns the data and
// how many input bytes it used.
func decodeLZMA2(b []byte, dictSize uint64) (out []byte, used int, err error) {
	var (
		d             lzmaDecoder
		needDictReset = true
		needProps     = true
		needState     bool
		dictStart     int
		p             int
	)
	for {
		c := b[p]
		p++
		if c == 0 {
			return out, p, nil
		}
		if c == 1 || c == 2 {
			if c == 1 {
				dictStart, needDictReset, needProps = len(out), false, true
			} else if needDictReset {
				return nil, 0, errors.New("no dictionary reset")
			}
			n := int(binary.BigEndian.Uint16(b[p:])) + 1
			p += 2
			out = append(out, b[p:p+n]...)
			p += n
			needState = true
			continue
		}
		if c < 0x80 {
			return nil, 0, fmt.Errorf("bad control byte %#x", c)
		}
		unc := (int(c&0x1f)<<16 | int(b[p])<<8 | int(b[p+1])) + 1
		comp := (int(b[p+2])<<8 | int(b[p+3])) + 1
		p += 4
		if c >= 0xE0 {
			dictStart, needDictReset = len(out), false
		} else if needDictReset {
			return nil, 0, errors.New("no dictionary reset")
		}
		switch {
		case c >= 0xC0:
			props := b[p]
			p++
			if props >= 9*5*5 {
				return nil, 0, errors.New("bad lc/lp/pb")
			}
			d.setProps(props)
			needProps = false
			d.reset()
		case needProps:
			return nil, 0, errors.New("properties required")
		case c >= 0xA0:
			d.reset()
		case needState:
			return nil, 0, errors.New("state reset required after an uncompressed chunk")
		}
		needState = false
		if d.lc != 3 || d.lp != 0 || d.pb != 2 {
			return nil, 0, errors.New("unexpected lc/lp/pb")
		}
		if comp > 1<<16 || unc > 1<<21 {
			return nil, 0, errors.New("chunk too large")
		}
		out, err = d.decode(out, dictStart, dictSize, unc, b[p:p+comp])
		if err != nil {
			return nil, 0, err
		}
		p += comp
	}
}

type rangeDecoder struct {
	in        []byte
	pos       int
	rng, code uint32
}

func (r *rangeDecoder) init(in []byte) error {
	if len(in) < 5 || in[0] != 0 {
		return errors.New("bad range coder start")
	}
	r.in, r.pos, r.rng = in, 5, 0xFFFFFFFF
	r.code = binary.BigEndian.Uint32(in[1:])
	return nil
}

func (r *rangeDecoder) norm() {
	if r.rng < 1<<24 {
		r.rng <<= 8
		r.code = r.code<<8 | uint32(r.in[r.pos])
		r.pos++
	}
}

func (r *rangeDecoder) bit(p *uint16) uint32 {
	bound := (r.rng >> 11) * uint32(*p)
	var b uint32
	if r.code < bound {
		r.rng = bound
		*p += (2048 - *p) >> 5
	} else {
		r.rng -= bound
		r.code -= bound
		*p -= *p >> 5
		b = 1
	}
	r.norm()
	return b
}

func (r *rangeDecoder) direct(n int) uint32 {
	var v uint32
	for ; n > 0; n-- {
		r.rng >>= 1
		r.code -= r.rng
		t := 0 - (r.code >> 31)
		r.code += r.rng & t
		v = v<<1 | (t + 1)
		r.norm()
	}
	return v
}

func (r *rangeDecoder) tree(probs []uint16, n int) uint32 {
	m := uint32(1)
	for i := 0; i < n; i++ {
		m = m<<1 | r.bit(&probs[m])
	}
	return m - 1<<n
}

func (r *rangeDecoder) reverse(probs []uint16, n int) uint32 {
	m, sym := uint32(1), uint32(0)
	for i := 0; i < n; i++ {
		b := r.bit(&probs[m])
		m = m<<1 | b
		sym |= b << i
	}
	return sym
}

type lenDecoder struct {
	choice, choice2 uint16
	low, mid        [16][8]uint16
	high            [256]uint16
}

func (l *lenDecoder) reset() {
	l.choice, l.choice2 = 1024, 1024
	for i := range l.low {
		for j := range l.low[i] {
			l.low[i][j], l.mid[i][j] = 1024, 1024
		}
	}
	for i := range l.high {
		l.high[i] = 1024
	}
}

func (l *lenDecoder) decode(r *rangeDecoder, posState uint32) int {
	if r.bit(&l.choice) == 0 {
		return 2 + int(r.tree(l.low[posState][:], 3))
	}
	if r.bit(&l.choice2) == 0 {
		return 10 + int(r.tree(l.mid[posState][:], 3))
	}
	return 18 + int(r.tree(l.high[:], 8))
}

type lzmaDecoder struct {
	lc, lp, pb uint
	state      int
	reps       [4]int
	isMatch    [12][16]uint16
	isRep      [12]uint16
	isRepG0    [12]uint16
	isRepG1    [12]uint16
	isRepG2    [12]uint16
	isRep0Long [12][16]uint16
	posSlot    [4][64]uint16
	posSpecial [115]uint16
	align      [16]uint16
	length     lenDecoder
	repLength  lenDecoder
	lit        []uint16
}

func (d *lzmaDecoder) setProps(p byte) {
	d.lc = uint(p % 9)
	p /= 9
	d.lp = uint(p % 5)
	d.pb = uint(p / 5)
}

func fillProbs(s []uint16) {
	for i := range s {
		s[i] = 1024
	}
}

func (d *lzmaDecoder) reset() {
	d.state = 0
	d.reps = [4]int{}
	for i := range d.isMatch {
		fillProbs(d.isMatch[i][:])
		fillProbs(d.isRep0Long[i][:])
	}
	fillProbs(d.isRep[:])
	fillProbs(d.isRepG0[:])
	fillProbs(d.isRepG1[:])
	fillProbs(d.isRepG2[:])
	for i := range d.posSlot {
		fillProbs(d.posSlot[i][:])
	}
	fillProbs(d.posSpecial[:])
	fillProbs(d.align[:])
	d.length.reset()
	d.repLength.reset()
	d.lit = make([]uint16, 0x300<<(d.lc+d.lp))
	fillProbs(d.lit)
}

func (d *lzmaDecoder) decode(out []byte, dictStart int, dictSize uint64, unc int, in []byte) ([]byte, error) {
	var r rangeDecoder
	if err := r.init(in); err != nil {
		return nil, err
	}
	end := len(out) + unc
	posMask := 1<<d.pb - 1
	for len(out) < end {
		pos := len(out) - dictStart
		posState := uint32(pos & posMask)
		st := d.state
		if r.bit(&d.isMatch[st][posState]) == 0 {
			var prev byte
			if pos > 0 {
				prev = out[len(out)-1]
			}
			probs := d.lit[0x300*((uint(pos)&(1<<d.lp-1))<<d.lc+uint(prev)>>(8-d.lc)):]
			sym := uint32(1)
			if st >= 7 {
				mb := uint32(out[len(out)-d.reps[0]-1])
				for sym < 0x100 {
					mbit := (mb >> 7) & 1
					mb <<= 1
					b := r.bit(&probs[(1+mbit)<<8+sym])
					sym = sym<<1 | b
					if mbit != b {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | r.bit(&probs[sym])
			}
			out = append(out, byte(sym))
			switch {
			case st < 4:
				d.state = 0
			case st < 10:
				d.state = st - 3
			default:
				d.state = st - 6
			}
			continue
		}
		var length int
		if r.bit(&d.isRep[st]) == 0 {
			length = d.length.decode(&r, posState)
			d.reps[3], d.reps[2], d.reps[1] = d.reps[2], d.reps[1], d.reps[0]
			lenState := min(length-2, 3)
			slot := r.tree(d.posSlot[lenState][:], 6)
			dist := slot
			if slot >= 4 {
				nd := int(slot>>1) - 1
				dist = (2 | slot&1) << nd
				if slot < 14 {
					dist += r.reverse(d.posSpecial[int(dist)-int(slot):], nd)
				} else {
					dist += r.direct(nd-4) << 4
					dist += r.reverse(d.align[:], 4)
				}
			}
			if dist == 0xFFFFFFFF {
				return nil, errors.New("end marker inside LZMA2 chunk")
			}
			d.reps[0] = int(dist)
			if st < 7 {
				d.state = 7
			} else {
				d.state = 10
			}
		} else {
			if len(out) == dictStart {
				return nil, errors.New("repeat with an empty dictionary")
			}
			if r.bit(&d.isRepG0[st]) == 0 {
				if r.bit(&d.isRep0Long[st][posState]) == 0 {
					if st < 7 {
						d.state = 9
					} else {
						d.state = 11
					}
					if d.reps[0] >= len(out)-dictStart {
						return nil, errors.New("distance beyond the dictionary")
					}
					out = append(out, out[len(out)-d.reps[0]-1])
					continue
				}
			} else {
				var dist int
				if r.bit(&d.isRepG1[st]) == 0 {
					dist = d.reps[1]
				} else {
					if r.bit(&d.isRepG2[st]) == 0 {
						dist = d.reps[2]
					} else {
						dist = d.reps[3]
						d.reps[3] = d.reps[2]
					}
					d.reps[2] = d.reps[1]
				}
				d.reps[1] = d.reps[0]
				d.reps[0] = dist
			}
			length = d.repLength.decode(&r, posState)
			if st < 7 {
				d.state = 8
			} else {
				d.state = 11
			}
		}
		if d.reps[0] >= len(out)-dictStart || uint64(d.reps[0]) >= dictSize {
			return nil, errors.New("distance beyond the dictionary")
		}
		if len(out)+length > end {
			return nil, errors.New("match crosses the end of the chunk")
		}
		for i := 0; i < length; i++ {
			out = append(out, out[len(out)-d.reps[0]-1])
		}
	}
	if r.pos != len(in) || r.code != 0 {
		return nil, fmt.Errorf("range coder ended at %d of %d with code %#x", r.pos, len(in), r.code)
	}
	return out, nil
}
