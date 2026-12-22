package koly

import (
	"encoding/binary"
	"fmt"
)

func decodeLZMA2(b []byte, dictSize uint64) (out []byte, used int, err error) {
	var (
		d             lzmaDecoder
		needDictReset = true
		needProps     = true
		dictStart     int
		p             int
	)
	for {
		if p >= len(b) {
			return nil, 0, fmt.Errorf("lzma2: truncated stream")
		}
		c := b[p]
		p++
		if c == 0 {
			return out, p, nil
		}
		if c == 1 || c == 2 {
			if c == 1 {
				dictStart, needDictReset, needProps = len(out), false, true
			} else if needDictReset {
				return nil, 0, fmt.Errorf("lzma2: missing dictionary reset")
			}
			if p+2 > len(b) {
				return nil, 0, fmt.Errorf("lzma2: truncated uncompressed chunk")
			}
			n := int(binary.BigEndian.Uint16(b[p:])) + 1
			p += 2
			if p+n > len(b) {
				return nil, 0, fmt.Errorf("lzma2: truncated uncompressed data")
			}
			out = append(out, b[p:p+n]...)
			p += n
			continue
		}
		if c < 0x80 {
			return nil, 0, fmt.Errorf("lzma2: bad control %#x", c)
		}
		if p+4 > len(b) {
			return nil, 0, fmt.Errorf("lzma2: truncated chunk header")
		}
		unc := (int(c&0x1f)<<16 | int(b[p])<<8 | int(b[p+1])) + 1
		comp := (int(b[p+2])<<8 | int(b[p+3])) + 1
		p += 4
		if c >= 0xE0 {
			dictStart, needDictReset = len(out), false
		} else if needDictReset {
			return nil, 0, fmt.Errorf("lzma2: missing dictionary reset")
		}
		switch {
		case c >= 0xC0:
			if p >= len(b) {
				return nil, 0, fmt.Errorf("lzma2: missing properties")
			}
			props := b[p]
			p++
			if props >= 9*5*5 {
				return nil, 0, fmt.Errorf("lzma2: bad properties")
			}
			d.setProps(props)
			needProps = false
			d.reset()
		case needProps:
			return nil, 0, fmt.Errorf("lzma2: properties required")
		case c >= 0xA0:
			d.reset()
		}
		if p+comp > len(b) {
			return nil, 0, fmt.Errorf("lzma2: truncated chunk")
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
		return fmt.Errorf("lzma: bad range coder start")
	}
	r.in, r.pos, r.rng = in, 5, 0xFFFFFFFF
	r.code = binary.BigEndian.Uint32(in[1:])
	return nil
}

func (r *rangeDecoder) norm() error {
	if r.rng < 1<<24 {
		if r.pos >= len(r.in) {
			return fmt.Errorf("lzma: truncated range coder")
		}
		r.rng <<= 8
		r.code = r.code<<8 | uint32(r.in[r.pos])
		r.pos++
	}
	return nil
}

func (r *rangeDecoder) bit(p *uint16) (uint32, error) {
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
	return b, r.norm()
}

func (r *rangeDecoder) direct(n int) (uint32, error) {
	var v uint32
	for ; n > 0; n-- {
		r.rng >>= 1
		r.code -= r.rng
		t := 0 - (r.code >> 31)
		r.code += r.rng & t
		v = v<<1 | (t + 1)
		if err := r.norm(); err != nil {
			return 0, err
		}
	}
	return v, nil
}

func (r *rangeDecoder) tree(probs []uint16, n int) (uint32, error) {
	m := uint32(1)
	for i := 0; i < n; i++ {
		b, err := r.bit(&probs[m])
		if err != nil {
			return 0, err
		}
		m = m<<1 | b
	}
	return m - 1<<n, nil
}

func (r *rangeDecoder) reverse(probs []uint16, n int) (uint32, error) {
	m, sym := uint32(1), uint32(0)
	for i := 0; i < n; i++ {
		b, err := r.bit(&probs[m])
		if err != nil {
			return 0, err
		}
		m = m<<1 | b
		sym |= b << i
	}
	return sym, nil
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

func (l *lenDecoder) decode(r *rangeDecoder, posState uint32) (int, error) {
	b, err := r.bit(&l.choice)
	if err != nil {
		return 0, err
	}
	if b == 0 {
		v, err := r.tree(l.low[posState][:], 3)
		return 2 + int(v), err
	}
	b, err = r.bit(&l.choice2)
	if err != nil {
		return 0, err
	}
	if b == 0 {
		v, err := r.tree(l.mid[posState][:], 3)
		return 10 + int(v), err
	}
	v, err := r.tree(l.high[:], 8)
	return 18 + int(v), err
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
		bit, err := r.bit(&d.isMatch[st][posState])
		if err != nil {
			return nil, err
		}
		if bit == 0 {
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
					b, err := r.bit(&probs[(1+mbit)<<8+sym])
					if err != nil {
						return nil, err
					}
					sym = sym<<1 | b
					if mbit != b {
						break
					}
				}
			}
			for sym < 0x100 {
				b, err := r.bit(&probs[sym])
				if err != nil {
					return nil, err
				}
				sym = sym<<1 | b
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
		bit, err = r.bit(&d.isRep[st])
		if err != nil {
			return nil, err
		}
		if bit == 0 {
			length, err = d.length.decode(&r, posState)
			if err != nil {
				return nil, err
			}
			d.reps[3], d.reps[2], d.reps[1] = d.reps[2], d.reps[1], d.reps[0]
			lenState := length - 2
			if lenState > 3 {
				lenState = 3
			}
			slot, err := r.tree(d.posSlot[lenState][:], 6)
			if err != nil {
				return nil, err
			}
			dist := slot
			if slot >= 4 {
				nd := int(slot>>1) - 1
				dist = (2 | slot&1) << nd
				if slot < 14 {
					extra, err := r.reverse(d.posSpecial[int(dist)-int(slot):], nd)
					if err != nil {
						return nil, err
					}
					dist += extra
				} else {
					direct, err := r.direct(nd - 4)
					if err != nil {
						return nil, err
					}
					align, err := r.reverse(d.align[:], 4)
					if err != nil {
						return nil, err
					}
					dist += direct<<4 + align
				}
			}
			if dist == 0xFFFFFFFF {
				return nil, fmt.Errorf("lzma: end marker inside chunk")
			}
			d.reps[0] = int(dist)
			if st < 7 {
				d.state = 7
			} else {
				d.state = 10
			}
		} else {
			if len(out) == dictStart {
				return nil, fmt.Errorf("lzma: repeat with empty dictionary")
			}
			g0, err := r.bit(&d.isRepG0[st])
			if err != nil {
				return nil, err
			}
			if g0 == 0 {
				long, err := r.bit(&d.isRep0Long[st][posState])
				if err != nil {
					return nil, err
				}
				if long == 0 {
					if st < 7 {
						d.state = 9
					} else {
						d.state = 11
					}
					if d.reps[0] >= len(out)-dictStart {
						return nil, fmt.Errorf("lzma: distance beyond dictionary")
					}
					out = append(out, out[len(out)-d.reps[0]-1])
					continue
				}
			} else {
				var dist int
				g1, err := r.bit(&d.isRepG1[st])
				if err != nil {
					return nil, err
				}
				if g1 == 0 {
					dist = d.reps[1]
				} else {
					g2, err := r.bit(&d.isRepG2[st])
					if err != nil {
						return nil, err
					}
					if g2 == 0 {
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
			length, err = d.repLength.decode(&r, posState)
			if err != nil {
				return nil, err
			}
			if st < 7 {
				d.state = 8
			} else {
				d.state = 11
			}
		}
		if d.reps[0] >= len(out)-dictStart || uint64(d.reps[0]) >= dictSize {
			return nil, fmt.Errorf("lzma: distance beyond dictionary")
		}
		if len(out)+length > end {
			return nil, fmt.Errorf("lzma: match crosses chunk end")
		}
		for i := 0; i < length; i++ {
			out = append(out, out[len(out)-d.reps[0]-1])
		}
	}
	return out, nil
}
