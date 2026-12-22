package koly

import (
	"bytes"
	"testing"
)

func TestLZFSECompressedRoundTrip(t *testing.T) {
	cases := [][]byte{
		[]byte("abcd"),
		[]byte("abc"),
		[]byte("hello, lzfse"),
		bytes.Repeat([]byte("EFI PART"), 32),
		bytes.Repeat([]byte{0x28, 0x73, 0x2a, 0xc1, 0x1f, 0xf8, 0xd2, 0x11}, 64),
		SampleHFSDisk()[:4096],
	}
	for i, in := range cases {
		enc := lzfseCompressed(in)
		got, err := decodeLZFSE(enc)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(got, in) {
			t.Fatalf("case %d: decoded %d bytes, want %d", i, len(got), len(in))
		}
	}
}

func TestLZFSERawStillDecodes(t *testing.T) {
	in := []byte("raw-lzfse-block")
	got, err := decodeLZFSE(lzfseRaw(in))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, in) {
		t.Fatalf("got %q", got)
	}
}

func TestLZFSECrossBlockMatch(t *testing.T) {
	first := bytes.Repeat([]byte("prev-block-bytes"), 4)
	second := first[:8]
	enc := append(encodeLZFSEBlock(first), encodeLZFSECopyPrev(len(first), len(second))...)
	enc = append(enc, 'b', 'v', 'x', '$')
	got, err := decodeLZFSE(enc)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte{}, first...), second...)
	if !bytes.Equal(got, want) {
		t.Fatalf("decoded %q, want %q", got, want)
	}
}
