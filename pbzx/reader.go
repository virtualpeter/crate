package pbzx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// HeaderSize is the pbzx magic plus the chunk-size field.
const HeaderSize = 12

// Chunk describes one pbzx record. Offset is the stored payload's offset
// from the start of the pbzx stream.
type Chunk struct {
	Uncompressed uint64
	Stored       uint64
	Offset       int64
}

// Reader expands a pbzx stream sequentially.
type Reader struct {
	r         io.Reader
	chunkSize uint64
	buf       []byte
	err       error
	done      bool
	decoded   uint64
}

// NewReader reads the pbzx header and returns a sequential decoder.
func NewReader(r io.Reader) (*Reader, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("pbzx: header: %w", err)
	}
	if string(hdr[:4]) != "pbzx" {
		return nil, errors.New("pbzx: bad magic")
	}
	chunk := binary.BigEndian.Uint64(hdr[4:])
	if chunk == 0 {
		return nil, errors.New("pbzx: chunk size is zero")
	}
	return &Reader{r: r, chunkSize: chunk}, nil
}

// ChunkSize is the uncompressed size declared in the header.
func (r *Reader) ChunkSize() uint64 { return r.chunkSize }

// Decoded is the number of payload bytes produced so far.
func (r *Reader) Decoded() uint64 { return r.decoded }

func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.buf) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if r.done {
			return 0, io.EOF
		}
		if err := r.fill(); err != nil {
			r.err = err
			if len(r.buf) == 0 {
				return 0, err
			}
			break
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	r.decoded += uint64(n)
	return n, nil
}

func (r *Reader) fill() error {
	var hdr [16]byte
	_, err := io.ReadFull(r.r, hdr[:])
	if err == io.EOF {
		r.done = true
		return io.EOF
	}
	if err != nil {
		return fmt.Errorf("pbzx: truncated chunk header: %w", err)
	}
	unc := binary.BigEndian.Uint64(hdr[:8])
	stored := binary.BigEndian.Uint64(hdr[8:])
	if unc > r.chunkSize {
		return fmt.Errorf("pbzx: chunk of %d exceeds chunk size %d", unc, r.chunkSize)
	}
	if stored > unc {
		return errors.New("pbzx: stored size exceeds uncompressed size")
	}
	if stored > uint64(maxChunkSize) {
		return fmt.Errorf("pbzx: stored chunk of %d is too large", stored)
	}
	data := make([]byte, stored)
	if _, err := io.ReadFull(r.r, data); err != nil {
		return fmt.Errorf("pbzx: truncated chunk: %w", err)
	}
	out, err := DecodeChunk(data, unc)
	if err != nil {
		return err
	}
	if unc != r.chunkSize {
		r.done = true
		var extra [1]byte
		n, readErr := r.r.Read(extra[:])
		if n > 0 {
			return errors.New("pbzx: short chunk before the end")
		}
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
	}
	r.buf = out
	return nil
}

// ScanChunks reads the pbzx header and every chunk header from a random
// access stream. The stored payloads are skipped, not decoded.
func ScanChunks(r io.ReaderAt, size int64) (chunkSize uint64, chunks []Chunk, err error) {
	if size < HeaderSize {
		return 0, nil, errors.New("pbzx: truncated header")
	}
	var hdr [HeaderSize]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return 0, nil, fmt.Errorf("pbzx: header: %w", err)
	}
	if string(hdr[:4]) != "pbzx" {
		return 0, nil, errors.New("pbzx: bad magic")
	}
	chunkSize = binary.BigEndian.Uint64(hdr[4:])
	if chunkSize == 0 {
		return 0, nil, errors.New("pbzx: chunk size is zero")
	}
	off := int64(HeaderSize)
	for off < size {
		if size-off < 16 {
			return 0, nil, errors.New("pbzx: truncated chunk header")
		}
		var rec [16]byte
		if _, err := r.ReadAt(rec[:], off); err != nil {
			return 0, nil, fmt.Errorf("pbzx: truncated chunk header: %w", err)
		}
		unc := binary.BigEndian.Uint64(rec[:8])
		stored := binary.BigEndian.Uint64(rec[8:])
		off += 16
		if unc > chunkSize {
			return 0, nil, fmt.Errorf("pbzx: chunk of %d exceeds chunk size %d", unc, chunkSize)
		}
		if stored > uint64(size-off) {
			return 0, nil, errors.New("pbzx: truncated chunk")
		}
		if stored > unc {
			return 0, nil, errors.New("pbzx: stored size exceeds uncompressed size")
		}
		chunks = append(chunks, Chunk{Uncompressed: unc, Stored: stored, Offset: off})
		off += int64(stored)
		if unc != chunkSize && off != size {
			return 0, nil, errors.New("pbzx: short chunk before the end")
		}
	}
	if off != size {
		return 0, nil, errors.New("pbzx: trailing bytes")
	}
	return chunkSize, chunks, nil
}

// DecodeChunkAt reads and expands one scanned chunk.
func DecodeChunkAt(r io.ReaderAt, c Chunk) ([]byte, error) {
	data := make([]byte, c.Stored)
	if _, err := r.ReadAt(data, c.Offset); err != nil {
		return nil, fmt.Errorf("pbzx: truncated chunk: %w", err)
	}
	return DecodeChunk(data, c.Uncompressed)
}
