package koly

import "fmt"

// decodeADC expands Apple Data Compression used by UDCO images.
func decodeADC(in []byte, outLen int) ([]byte, error) {
	out := make([]byte, 0, outLen)
	i := 0
	for i < len(in) && len(out) < outLen {
		c := in[i]
		i++
		switch {
		case c&0x80 != 0:
			n := int(c&0x7f) + 1
			if i+n > len(in) {
				return nil, fmt.Errorf("adc: truncated literal")
			}
			out = append(out, in[i:i+n]...)
			i += n
		case c&0x40 != 0:
			if i+1 >= len(in) {
				return nil, fmt.Errorf("adc: truncated long match")
			}
			n := int(c&0x3f) + 4
			dist := int(in[i])<<8 | int(in[i+1])
			i += 2
			if err := adcCopy(&out, dist, n); err != nil {
				return nil, err
			}
		default:
			if i >= len(in) {
				return nil, fmt.Errorf("adc: truncated short match")
			}
			n := int(c>>2) + 3
			dist := int(c&3)<<8 | int(in[i])
			i++
			if err := adcCopy(&out, dist, n); err != nil {
				return nil, err
			}
		}
	}
	if len(out) != outLen {
		return nil, fmt.Errorf("adc: decoded %d bytes, want %d", len(out), outLen)
	}
	return out, nil
}

func adcCopy(out *[]byte, dist, n int) error {
	if dist < 0 || dist >= len(*out) && dist != 0 {
		if dist != 0 {
			return fmt.Errorf("adc: distance %d beyond output", dist)
		}
	}
	if dist == 0 {
		if len(*out) == 0 {
			return fmt.Errorf("adc: zero distance with empty output")
		}
		b := (*out)[len(*out)-1]
		for i := 0; i < n; i++ {
			*out = append(*out, b)
		}
		return nil
	}
	if dist >= len(*out) {
		return fmt.Errorf("adc: distance %d beyond output", dist)
	}
	for i := 0; i < n; i++ {
		*out = append(*out, (*out)[len(*out)-dist-1])
	}
	return nil
}
