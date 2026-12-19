package pkg

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math/rand/v2"
	"testing"
)

func TestParallelGzip(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	words := []string{"alpha ", "beta ", "gamma ", "delta\n"}
	sample := func(n int) []byte {
		var b bytes.Buffer
		for b.Len() < n {
			if rng.IntN(8) == 0 {
				b.WriteByte(byte(rng.Uint32()))
			} else {
				b.WriteString(words[rng.IntN(len(words))])
			}
		}
		return b.Bytes()[:n]
	}
	for _, n := range []int{0, 1, gzipWindow, gzipChunk - 1, gzipChunk, gzipChunk + 1, 5*gzipChunk + 12345} {
		data := sample(n)
		var out bytes.Buffer
		g, err := newParallelGzip(&out, gzip.DefaultCompression)
		if err != nil {
			t.Fatal(err)
		}
		// Uneven writes cross chunk boundaries at arbitrary points.
		for rest := data; len(rest) > 0; {
			k := min(len(rest), 1+rng.IntN(300000))
			if _, err := g.Write(rest[:k]); err != nil {
				t.Fatal(err)
			}
			rest = rest[k:]
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		compressed := out.Bytes()
		if !bytes.HasPrefix(compressed, []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 3}) {
			t.Fatalf("%d bytes: unexpected gzip header % x", n, compressed[:10])
		}
		// bytes.Reader is an io.ByteReader, so gzip reads no further than
		// the member's trailer and any trailing bytes stay unread.
		src := bytes.NewReader(compressed)
		r, err := gzip.NewReader(src)
		if err != nil {
			t.Fatal(err)
		}
		r.Multistream(false)
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%d bytes: round trip mismatch", n)
		}
		if src.Len() != 0 {
			t.Fatalf("%d bytes: %d bytes after the gzip member", n, src.Len())
		}
		if n > 4*gzipWindow && len(compressed) > n/2 {
			t.Errorf("%d bytes compressed only to %d", n, len(compressed))
		}
	}
}

type brokenWriter struct{ after int }

func (w *brokenWriter) Write(p []byte) (int, error) {
	if w.after <= 0 {
		return 0, io.ErrClosedPipe
	}
	w.after--
	return len(p), nil
}

func TestParallelGzipWriteError(t *testing.T) {
	g, err := newParallelGzip(&brokenWriter{after: 2}, gzip.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 4*gzipChunk)
	for range 4 {
		g.Write(data)
	}
	if err := g.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost write error: %v", err)
	}
}
