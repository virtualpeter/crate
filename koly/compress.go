package koly

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"fmt"
	"io"
)

const (
	chunkZero    = 0x00000000
	chunkRaw     = 0x00000001
	chunkIgnore  = 0x00000002
	chunkADC     = 0x80000004
	chunkZlib    = 0x80000005
	chunkBzip2   = 0x80000006
	chunkLZFSE   = 0x80000007
	chunkLZMA    = 0x80000008
	chunkComment = 0x7ffffffe
	chunkEnd     = 0xffffffff
)

func decodeChunk(kind uint32, in []byte, outLen int) ([]byte, error) {
	switch kind {
	case chunkZero, chunkIgnore:
		return make([]byte, outLen), nil
	case chunkRaw:
		if len(in) != outLen {
			return nil, fmt.Errorf("raw chunk is %d bytes, want %d", len(in), outLen)
		}
		return in, nil
	case chunkADC:
		return decodeADC(in, outLen)
	case chunkZlib:
		return inflateZlib(in, outLen)
	case chunkBzip2:
		return inflateBzip2(in, outLen)
	case chunkLZFSE:
		out, err := decodeLZFSE(in)
		if err != nil {
			return nil, err
		}
		if len(out) != outLen {
			return nil, fmt.Errorf("lzfse chunk decoded %d bytes, want %d", len(out), outLen)
		}
		return out, nil
	case chunkLZMA:
		out, err := decodeXZ(in)
		if err != nil {
			return nil, err
		}
		if len(out) != outLen {
			return nil, fmt.Errorf("lzma chunk decoded %d bytes, want %d", len(out), outLen)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported UDIF chunk type %#x", kind)
	}
}

func inflateZlib(in []byte, outLen int) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(in))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, int64(outLen)+1))
	if err != nil {
		return nil, err
	}
	if len(out) != outLen {
		return nil, fmt.Errorf("zlib chunk decoded %d bytes, want %d", len(out), outLen)
	}
	return out, nil
}

func inflateBzip2(in []byte, outLen int) ([]byte, error) {
	r := bzip2.NewReader(bytes.NewReader(in))
	out, err := io.ReadAll(io.LimitReader(r, int64(outLen)+1))
	if err != nil {
		return nil, err
	}
	if len(out) != outLen {
		return nil, fmt.Errorf("bzip2 chunk decoded %d bytes, want %d", len(out), outLen)
	}
	return out, nil
}
