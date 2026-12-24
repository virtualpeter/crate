package pbzx

import (
	"bytes"
	"io"
	"testing"
)

func TestReaderRoundTrip(t *testing.T) {
	data := textLike(64<<10+123, 1)
	packed := compress(t, data, Options{ChunkSize: 16 << 10, Workers: 1})
	r, err := NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("reader decoded %d bytes, want %d", len(got), len(data))
	}
}

func TestScanChunks(t *testing.T) {
	data := binaryLike(40<<10, 2)
	packed := compress(t, data, Options{ChunkSize: 16 << 10, Workers: 1})
	_, chunks, err := ScanChunks(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 {
		t.Fatalf("chunks=%d", len(chunks))
	}
	var out []byte
	for _, c := range chunks {
		part, err := DecodeChunkAt(bytes.NewReader(packed), c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, part...)
	}
	if !bytes.Equal(out, data) {
		t.Fatal("scanned chunks decoded different bytes")
	}
}

func TestDecodeXZ(t *testing.T) {
	data := textLike(8<<10+17, 3)
	packed := compress(t, data, Options{ChunkSize: 16 << 10, Workers: 1})
	_, chunks, err := ScanChunks(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || chunks[0].Stored == chunks[0].Uncompressed {
		t.Fatalf("want one xz chunk, got %+v", chunks)
	}
	stored := packed[chunks[0].Offset : chunks[0].Offset+int64(chunks[0].Stored)]
	got, err := DecodeXZ(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("DecodeXZ decoded %d bytes, want %d", len(got), len(data))
	}
}

func TestReaderRejects(t *testing.T) {
	if _, err := NewReader(bytes.NewReader([]byte("nope"))); err == nil {
		t.Fatal("accepted a short header")
	}
	if _, err := NewReader(bytes.NewReader([]byte("pbzx\x00\x00\x00\x00\x00\x00\x00\x00"))); err == nil {
		t.Fatal("accepted a zero chunk size")
	}
}
