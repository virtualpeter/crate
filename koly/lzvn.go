package koly

import (
	"encoding/binary"
	"fmt"
)

const (
	lzvnSmlD = iota
	lzvnMedD
	lzvnLrgD
	lzvnPreD
	lzvnSmlL
	lzvnLrgL
	lzvnSmlM
	lzvnLrgM
	lzvnNop
	lzvnEos
	lzvnUdef
)

var lzvnOps = func() [256]byte {
	var t [256]byte
	for i := range t {
		t[i] = lzvnUdef
	}
	set := func(op byte, kind byte) { t[op] = kind }
	for _, base := range []byte{0, 8, 16, 24, 32, 40, 48, 56, 64, 72, 80, 88, 96, 104, 128, 136, 144, 152, 192, 200} {
		for i := byte(0); i < 6; i++ {
			set(base+i, lzvnSmlD)
		}
		set(base+7, lzvnLrgD)
	}
	for _, op := range []byte{70, 78, 86, 94, 102, 110, 134, 142, 150, 158, 198, 206} {
		set(op, lzvnPreD)
	}
	for op := 160; op <= 191; op++ {
		set(byte(op), lzvnMedD)
	}
	set(224, lzvnLrgL)
	for op := 225; op <= 239; op++ {
		set(byte(op), lzvnSmlL)
	}
	set(240, lzvnLrgM)
	for op := 241; op <= 255; op++ {
		set(byte(op), lzvnSmlM)
	}
	set(6, lzvnEos)
	set(14, lzvnNop)
	set(22, lzvnNop)
	return t
}()

// decodeLZVN expands a raw LZVN opcode stream.
func decodeLZVN(in []byte, outLen int) ([]byte, error) {
	out := make([]byte, 0, max(outLen, 0))
	i := 0
	dist := 0
	for i < len(in) {
		opc := in[i]
		switch lzvnOps[opc] {
		case lzvnEos:
			if i+8 > len(in) {
				return nil, fmt.Errorf("lzvn: truncated eos")
			}
			if outLen >= 0 && len(out) != outLen {
				return nil, fmt.Errorf("lzvn: decoded %d bytes, want %d", len(out), outLen)
			}
			return out, nil
		case lzvnNop:
			i++
		case lzvnSmlL:
			n := int(opc & 0x0f)
			i++
			if i+n > len(in) {
				return nil, fmt.Errorf("lzvn: truncated literal")
			}
			out = append(out, in[i:i+n]...)
			i += n
		case lzvnLrgL:
			if i+2 > len(in) {
				return nil, fmt.Errorf("lzvn: truncated large literal")
			}
			n := int(in[i+1]) + 16
			i += 2
			if i+n > len(in) {
				return nil, fmt.Errorf("lzvn: truncated literal")
			}
			out = append(out, in[i:i+n]...)
			i += n
		case lzvnSmlM:
			n := int(opc & 0x0f)
			i++
			if err := lzvnCopy(&out, dist, n); err != nil {
				return nil, err
			}
		case lzvnLrgM:
			if i+2 > len(in) {
				return nil, fmt.Errorf("lzvn: truncated large match")
			}
			n := int(in[i+1]) + 16
			i += 2
			if err := lzvnCopy(&out, dist, n); err != nil {
				return nil, err
			}
		case lzvnSmlD, lzvnMedD, lzvnLrgD, lzvnPreD:
			L, M, D, n, err := lzvnMatch(in[i:], opc, dist)
			if err != nil {
				return nil, err
			}
			if i+n+L > len(in) {
				return nil, fmt.Errorf("lzvn: truncated match literal")
			}
			out = append(out, in[i+n:i+n+L]...)
			if err := lzvnCopy(&out, D, M); err != nil {
				return nil, err
			}
			dist = D
			i += n + L
		default:
			return nil, fmt.Errorf("lzvn: undefined opcode %#x", opc)
		}
		if outLen >= 0 && len(out) > outLen {
			return nil, fmt.Errorf("lzvn: output exceeds %d bytes", outLen)
		}
	}
	if outLen >= 0 && len(out) != outLen {
		return nil, fmt.Errorf("lzvn: decoded %d bytes, want %d", len(out), outLen)
	}
	return out, nil
}

func lzvnMatch(in []byte, opc byte, prev int) (L, M, D, n int, err error) {
	switch lzvnOps[opc] {
	case lzvnSmlD:
		if len(in) < 2 {
			return 0, 0, 0, 0, fmt.Errorf("lzvn: truncated small match")
		}
		return int(opc >> 6), int(opc>>3)&7 + 3, int(opc&7)<<8 | int(in[1]), 2, nil
	case lzvnMedD:
		if len(in) < 3 {
			return 0, 0, 0, 0, fmt.Errorf("lzvn: truncated medium match")
		}
		opc23 := binary.LittleEndian.Uint16(in[1:])
		return int(opc>>3) & 3, int((opc&7)<<2|byte(opc23&3)) + 3, int(opc23 >> 2), 3, nil
	case lzvnLrgD:
		if len(in) < 3 {
			return 0, 0, 0, 0, fmt.Errorf("lzvn: truncated large match")
		}
		return int(opc >> 6), int(opc>>3)&7 + 3, int(binary.LittleEndian.Uint16(in[1:])), 3, nil
	case lzvnPreD:
		if prev == 0 {
			return 0, 0, 0, 0, fmt.Errorf("lzvn: previous distance is unset")
		}
		return int(opc >> 6), int(opc>>3)&7 + 3, prev, 1, nil
	default:
		return 0, 0, 0, 0, fmt.Errorf("lzvn: undefined opcode %#x", opc)
	}
}

func lzvnCopy(out *[]byte, dist, n int) error {
	if dist <= 0 || dist > len(*out) {
		return fmt.Errorf("lzvn: bad distance %d", dist)
	}
	for i := 0; i < n; i++ {
		*out = append(*out, (*out)[len(*out)-dist])
	}
	return nil
}
