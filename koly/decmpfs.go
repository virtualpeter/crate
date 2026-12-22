package koly

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
)

const decmpfsMagic = 0x636d7066 // cmpf

func decodeDecmpfs(xattr, rsrc []byte) ([]byte, error) {
	if len(xattr) < 16 {
		return nil, fmt.Errorf("decmpfs: short header")
	}
	if binary.LittleEndian.Uint32(xattr[0:]) != decmpfsMagic {
		return nil, fmt.Errorf("decmpfs: bad magic")
	}
	typ := binary.LittleEndian.Uint32(xattr[4:])
	size := binary.LittleEndian.Uint64(xattr[8:])
	payload := xattr[16:]
	switch typ {
	case 1:
		if len(rsrc) > 0 {
			return rsrc, nil
		}
		return payload, nil
	case 3:
		return inflateDecmpfsZlib(rsrc, int(size))
	case 4:
		return inflateDecmpfsZlib(payload, int(size))
	case 7:
		return decodeLZVN(rsrc, int(size))
	case 8:
		return decodeLZVN(payload, int(size))
	case 11:
		out, err := decodeLZFSE(rsrc)
		if err != nil {
			return nil, err
		}
		if uint64(len(out)) != size {
			return nil, fmt.Errorf("decmpfs: lzfse decoded %d bytes, want %d", len(out), size)
		}
		return out, nil
	case 12:
		out, err := decodeLZFSE(payload)
		if err != nil {
			return nil, err
		}
		if uint64(len(out)) != size {
			return nil, fmt.Errorf("decmpfs: lzfse decoded %d bytes, want %d", len(out), size)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("decmpfs: unsupported compression type %d", typ)
	}
}

func inflateDecmpfsZlib(in []byte, size int) ([]byte, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("decmpfs: empty zlib payload")
	}
	// Some resource forks prefix the stream with a 0xF padding byte.
	try := in
	if in[0] == 0xff {
		try = in[1:]
	}
	r, err := zlib.NewReader(bytes.NewReader(try))
	if err != nil && try[0] != in[0] {
		r, err = zlib.NewReader(bytes.NewReader(in))
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, int64(size)+1))
	if err != nil {
		return nil, err
	}
	if len(out) != size {
		return nil, fmt.Errorf("decmpfs: zlib decoded %d bytes, want %d", len(out), size)
	}
	return out, nil
}

func decmpfsSize(xattr []byte) (int64, bool) {
	if len(xattr) < 16 || binary.LittleEndian.Uint32(xattr[0:]) != decmpfsMagic {
		return 0, false
	}
	return int64(binary.LittleEndian.Uint64(xattr[8:])), true
}
