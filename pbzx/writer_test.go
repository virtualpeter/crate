package pbzx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

// lzma2Controls lists the type of every LZMA2 chunk in an .xz file made by
// compressXZ (fixed 12-byte stream and block headers): the control byte,
// without the size bits an LZMA chunk's control byte also carries.
func lzma2Controls(t *testing.T, xz []byte) []byte {
	t.Helper()
	var controls []byte
	p := 24
	for {
		c := xz[p]
		if c >= 0x80 {
			controls = append(controls, c&0xE0)
		} else {
			controls = append(controls, c)
		}
		switch {
		case c == 0:
			return controls
		case c == 1 || c == 2:
			p += 3 + int(binary.BigEndian.Uint16(xz[p+1:])) + 1
		case c >= 0x80:
			comp := int(binary.BigEndian.Uint16(xz[p+3:])) + 1
			p += 5 + comp
			if c >= 0xC0 {
				p++
			}
		default:
			t.Fatalf("bad control byte %#x", c)
		}
	}
}

// TestLZMA2Resets drives the encoder through every LZMA2 chunk type:
// compressible data, then data too random to compress (stored), then
// compressible data again, which must announce a state reset (0xA0).
func TestLZMA2Resets(t *testing.T) {
	cases := map[string]struct {
		data  []byte
		first byte
		want  []byte
	}{
		"compressible start": {
			data:  append(append(textLike(200000, 1), randomBytes(300000, 2)...), textLike(200000, 3)...),
			first: 0xE0, want: []byte{0x02, 0xA0},
		},
		"random start": {
			data:  append(randomBytes(200000, 4), textLike(200000, 5)...),
			first: 0x01, want: []byte{0xC0},
		},
	}
	for name, tc := range cases {
		out := compressXZ(newEncoder(), nil, tc.data)
		got, err := decodeXZ(out)
		if err != nil || !bytes.Equal(got, tc.data) {
			t.Fatalf("%s: round trip: %v", name, err)
		}
		controls := lzma2Controls(t, out)
		if controls[0] != tc.first {
			t.Errorf("%s: first chunk %#x, want %#x", name, controls[0], tc.first)
		}
		for _, c := range tc.want {
			if !bytes.Contains(controls, []byte{c}) {
				t.Errorf("%s: no chunk with control %#x in % x", name, c, controls)
			}
		}
		if controls[len(controls)-1] != 0 {
			t.Errorf("%s: missing end marker", name)
		}
	}
}

func TestNewWriterDefaults(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got := buf.Bytes(); !bytes.Equal(got, []byte("pbzx\x00\x00\x00\x00\x01\x00\x00\x00")) {
		t.Fatalf("header %x", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 12 {
		t.Fatalf("empty input wrote %d bytes", buf.Len())
	}
}

func TestHeaderWriteError(t *testing.T) {
	if _, err := NewWriter(&errWriter{n: 0}); err == nil {
		t.Fatal("header write error not returned")
	}
}

func TestWriteAfterClose(t *testing.T) {
	w, err := NewWriterOptions(io.Discard, Options{ChunkSize: minChunkSize})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("more")); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("Write after Close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestEncoderPanicIsAnError(t *testing.T) {
	// A broken encoder stands in for an encoder bug. The Writer must report
	// it, not crash, and must not reuse that encoder.
	w, err := NewWriterOptions(io.Discard, Options{ChunkSize: minChunkSize, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	broken := &encoder{} // no parser nodes: parse indexes out of range
	w.encoders <- broken
	if _, err := w.Write(make([]byte, minChunkSize)); err != nil {
		t.Fatal(err)
	}
	err = w.Close()
	if err == nil || !strings.Contains(err.Error(), "encoder failure") {
		t.Fatalf("Close returned %v", err)
	}
	select {
	case e := <-w.encoders:
		if e == broken {
			t.Error("the encoder that panicked was put back in the pool")
		}
	default:
	}
}

func TestPools(t *testing.T) {
	w, err := NewWriterOptions(io.Discard, Options{ChunkSize: minChunkSize, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// A full pool drops extra items rather than blocking.
	for i := 0; i < cap(w.buffers)+2; i++ {
		w.putBuf(make([]byte, 0, minChunkSize))
	}
	for i := 0; i < cap(w.encoders)+2; i++ {
		w.putEncoder(newEncoder())
	}
	if len(w.buffers) != cap(w.buffers) || len(w.encoders) != cap(w.encoders) {
		t.Errorf("pools hold %d buffers and %d encoders", len(w.buffers), len(w.encoders))
	}
	// A buffer too small for a chunk is never pooled.
	for len(w.buffers) > 0 {
		<-w.buffers
	}
	w.putBuf(make([]byte, 0, minChunkSize-1))
	if len(w.buffers) != 0 {
		t.Error("a short buffer was pooled")
	}
}
