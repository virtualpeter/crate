package pbzx

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func compress(t testing.TB, data []byte, o Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriterOptions(&buf, o)
	if err != nil {
		t.Fatal(err)
	}
	// Write in odd pieces to exercise buffering.
	for rest := data; len(rest) > 0; {
		n := min(len(rest), 1+len(rest)/3+7)
		if _, err := w.Write(rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func roundTrip(t testing.TB, data []byte, o Options) (packed []byte, kinds []string) {
	t.Helper()
	packed = compress(t, data, o)
	got, kinds, err := decodePbzx(packed)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("round trip differs: %d bytes in, %d out", len(data), len(got))
	}
	return packed, kinds
}

// Test data generators.

func randomBytes(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

func textLike(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := make([]string, 400)
	for i := range words {
		w := make([]byte, 2+r.Intn(9))
		for j := range w {
			w[j] = byte('a' + r.Intn(26))
		}
		words[i] = string(w)
	}
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(words[int(r.ExpFloat64()*40)%len(words)])
		b.WriteByte(" \n,."[r.Intn(4)])
	}
	return b.Bytes()[:n]
}

// binaryLike resembles executable code: structured records, repeated runs
// at assorted distances, and noise.
func binaryLike(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, 0, n+300)
	for len(b) < n {
		switch r.Intn(5) {
		case 0:
			var rec [16]byte
			binary.LittleEndian.PutUint32(rec[:], uint32(len(b)))
			binary.LittleEndian.PutUint32(rec[4:], uint32(r.Intn(64)))
			b = append(b, rec[:]...)
		case 1:
			if len(b) > 64 {
				d := 1 + r.Intn(min(len(b), 1<<uint(4+r.Intn(18))))
				l := 2 + r.Intn(200)
				for i := 0; i < l; i++ {
					b = append(b, b[len(b)-d])
				}
			}
		case 2:
			k := 1 + r.Intn(40)
			for i := 0; i < k; i++ {
				b = append(b, byte(r.Intn(256)))
			}
		case 3:
			b = append(b, bytes.Repeat([]byte{byte(r.Intn(3))}, 1+r.Intn(300))...)
		default:
			b = append(b, 0x48, 0x8b, byte(r.Intn(8))<<3|5, byte(r.Intn(4)), 0, 0, 0)
		}
	}
	return b[:n]
}

func TestRoundTrip(t *testing.T) {
	cases := map[string][]byte{
		"empty":     nil,
		"one":       {0x42},
		"two":       {1, 1},
		"three":     {1, 2, 3},
		"four":      {0, 0, 0, 0},
		"five":      []byte("hello"),
		"zeros64k":  make([]byte, 1<<16),
		"zeros1M":   make([]byte, 1<<20),
		"random1":   randomBytes(1, 1),
		"random100": randomBytes(100, 2),
		"random70k": randomBytes(70000, 3),
		"text":      textLike(300000, 4),
		"binary":    binaryLike(500000, 5),
		"repeat":    bytes.Repeat([]byte("0123456789abcdef"), 40000),
		"ramp": func() []byte {
			b := make([]byte, 100000)
			for i := range b {
				b[i] = byte(i)
			}
			return b
		}(),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			roundTrip(t, data, Options{})
		})
	}
}

func TestSizes(t *testing.T) {
	src := binaryLike(200000, 9)
	for n := 0; n < 600; n++ {
		roundTrip(t, src[:n], Options{Workers: 1})
	}
	for _, n := range []int{4095, 4096, 4097, 65535, 65536, 65537, 131071, 131072, 131073} {
		roundTrip(t, src[:n%len(src)], Options{})
	}
}

func TestChunking(t *testing.T) {
	data := binaryLike(1<<20+12345, 11)
	for _, cs := range []int{1 << 10, 4096, 65536, 100000, 1 << 20} {
		t.Run(fmt.Sprint(cs), func(t *testing.T) {
			packed, kinds := roundTrip(t, data, Options{ChunkSize: cs})
			want := (len(data) + cs - 1) / cs
			if len(kinds) != want {
				t.Fatalf("%d chunks, want %d", len(kinds), want)
			}
			if got := binary.BigEndian.Uint64(packed[4:]); got != uint64(cs) {
				t.Fatalf("header chunk size %d, want %d", got, cs)
			}
		})
	}
}

func TestStoredRaw(t *testing.T) {
	// Random data cannot be compressed, so each chunk is stored raw, and a
	// final chunk too short for the xz framing is raw whatever it holds.
	data := append(randomBytes(3<<16, 21), 7, 7, 7, 7)
	_, kinds := roundTrip(t, data, Options{ChunkSize: 1 << 16})
	for i, k := range kinds {
		if k != "raw" {
			t.Errorf("chunk %d is %s, want raw", i, k)
		}
	}
	data = append(bytes.Repeat([]byte{1}, 1<<16), 1, 2, 3, 4)
	_, kinds = roundTrip(t, data, Options{ChunkSize: 1 << 16})
	if len(kinds) != 2 || kinds[0] != "xz" || kinds[1] != "raw" {
		t.Errorf("kinds %v, want [xz raw]", kinds)
	}
}

func TestDeterministic(t *testing.T) {
	data := binaryLike(3<<20, 31)
	want := compress(t, data, Options{ChunkSize: 1 << 18, Workers: 1})
	for _, w := range []int{2, 3, 8} {
		if got := compress(t, data, Options{ChunkSize: 1 << 18, Workers: w}); !bytes.Equal(got, want) {
			t.Fatalf("output with %d workers differs", w)
		}
	}
	if got := compress(t, data, Options{ChunkSize: 1 << 18, Workers: 1}); !bytes.Equal(got, want) {
		t.Fatal("output differs between runs")
	}
}

func TestEncoderReuse(t *testing.T) {
	// A pooled encoder must not carry state from one chunk to the next.
	a, b := binaryLike(300000, 41), textLike(300000, 42)
	fresh := func(data []byte) []byte {
		return compressXZ(newEncoder(), nil, data)
	}
	e := newEncoder()
	for _, data := range [][]byte{a, b, a, b[:1000], a} {
		got := compressXZ(e, nil, data)
		if !bytes.Equal(got, fresh(data)) {
			t.Fatal("reused encoder produced different output")
		}
	}
}

func TestLongRange(t *testing.T) {
	// Content repeated just inside and beyond the 8 MiB dictionary. The
	// decoder rejects any distance that reaches past it.
	block := randomBytes(1<<20, 51)
	filler := func(n int, seed int64) []byte { return randomBytes(n, seed) }
	var data []byte
	data = append(data, block...)
	data = append(data, filler(dictSize-len(block)-4096, 52)...)
	data = append(data, block[:2048]...) // distance just under the dictionary
	data = append(data, filler(4096, 53)...)
	data = append(data, block[1<<19:1<<19+4096]...) // distance beyond it
	data = append(data, binaryLike(50000, 54)...)
	packed, _ := roundTrip(t, data, Options{ChunkSize: 1 << 25})
	if len(packed) > len(data)-4000 {
		t.Errorf("repeat within the dictionary was not found: %d of %d", len(packed), len(data))
	}
}

func TestLongMatches(t *testing.T) {
	// Runs that are far longer than one LZMA2 chunk can hold.
	data := bytes.Repeat([]byte{0xAB}, 5<<20)
	data = append(data, randomBytes(1000, 61)...)
	data = append(data, bytes.Repeat([]byte("xyz"), 700000)...)
	packed, _ := roundTrip(t, data, Options{ChunkSize: 1 << 24})
	if len(packed) > 4000 {
		t.Errorf("%d bytes for highly repetitive data", len(packed))
	}
}

func TestCompressionBeatsLimits(t *testing.T) {
	// Not a benchmark: a guard that the parser is doing real work.
	data := textLike(1<<20, 71)
	packed, _ := roundTrip(t, data, Options{})
	if r := float64(len(packed)) / float64(len(data)); r > 0.40 {
		t.Errorf("text compressed to %.1f%%", r*100)
	}
}

type errWriter struct{ n int }

func (w *errWriter) Write(p []byte) (int, error) {
	if w.n--; w.n < 0 {
		return 0, fmt.Errorf("disk full")
	}
	return len(p), nil
}

func TestWriteError(t *testing.T) {
	w, err := NewWriterOptions(&errWriter{n: 2}, Options{ChunkSize: 1 << 12, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	data := binaryLike(1<<12, 81)
	var werr error
	for i := 0; i < 200 && werr == nil; i++ {
		_, werr = w.Write(data)
	}
	cerr := w.Close()
	if werr == nil && cerr == nil {
		t.Fatal("write error was not reported")
	}
	if cerr == nil || !strings.Contains(cerr.Error(), "disk full") {
		t.Errorf("Close returned %v", cerr)
	}
}

func TestOptionsValidation(t *testing.T) {
	for _, cs := range []int{-1, 5, maxChunkSize + 1} {
		if _, err := NewWriterOptions(&bytes.Buffer{}, Options{ChunkSize: cs}); err == nil {
			t.Errorf("chunk size %d accepted", cs)
		}
	}
}

func TestSystemXZ(t *testing.T) {
	xz, err := exec.LookPath("xz")
	if err != nil {
		t.Skip("xz not installed")
	}
	for name, data := range map[string][]byte{
		"binary": binaryLike(2<<20, 91),
		"text":   textLike(1<<20, 92),
		"zeros":  make([]byte, 3<<20),
	} {
		t.Run(name, func(t *testing.T) {
			out := compressXZ(newEncoder(), nil, data)
			cmd := exec.Command(xz, "-dc", "--single-stream")
			cmd.Stdin = bytes.NewReader(out)
			var so, se bytes.Buffer
			cmd.Stdout, cmd.Stderr = &so, &se
			if err := cmd.Run(); err != nil {
				t.Fatalf("xz -d: %v: %s", err, se.String())
			}
			if !bytes.Equal(so.Bytes(), data) {
				t.Fatal("xz decoded different bytes")
			}
			path := filepath.Join(t.TempDir(), "chunk.xz")
			if err := os.WriteFile(path, out, 0o644); err != nil {
				t.Fatal(err)
			}
			list := exec.Command(xz, "--list", "--robot", path)
			if lo, err := list.CombinedOutput(); err != nil {
				t.Fatalf("xz --list: %v: %s", err, lo)
			}
		})
	}
}

func TestDecoderRejects(t *testing.T) {
	// The reference decoder must not be a rubber stamp.
	data := binaryLike(100000, 101)
	good := compressXZ(newEncoder(), nil, data)
	if _, err := decodeXZ(good); err != nil {
		t.Fatal(err)
	}
	for _, off := range []int{0, 7, 9, 13, 30, len(good) / 2, len(good) - 5, len(good) - 1} {
		bad := bytes.Clone(good)
		bad[off] ^= 0x10
		if got, err := decodeXZ(bad); err == nil && bytes.Equal(got, data) {
			t.Errorf("corruption at %d went unnoticed", off)
		}
	}
	if _, err := decodeXZ(good[:len(good)-4]); err == nil {
		t.Error("truncated stream accepted")
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte(nil))
	f.Add([]byte("abcabcabcabcabcabc"))
	f.Add(bytes.Repeat([]byte{0}, 3000))
	f.Add(binaryLike(5000, 111))
	f.Add(textLike(5000, 112))
	f.Fuzz(func(t *testing.T, data []byte) {
		roundTrip(t, data, Options{ChunkSize: 1 << 12, Workers: 2})
		got, err := decodeXZ(compressXZ(newEncoder(), nil, data))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("xz round trip: %v", err)
		}
	})
}

func BenchmarkCompress(b *testing.B) {
	data := binaryLike(8<<20, 121)
	b.SetBytes(int64(len(data)))
	e := newEncoder()
	for i := 0; i < b.N; i++ {
		compressXZ(e, nil, data)
	}
}

// TestSample compresses the file named by PBZX_SAMPLE and reports the size
// and speed next to xz -6. It is a measurement, not a check.
func TestSample(t *testing.T) {
	path := os.Getenv("PBZX_SAMPLE")
	if path == "" {
		t.Skip("PBZX_SAMPLE not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	packed, _ := roundTrip(t, data, Options{Workers: 1})
	t.Logf("pbzx: %d -> %d (%.1f%%) in %v single-threaded", len(data), len(packed), 100*float64(len(packed))/float64(len(data)), time.Since(start))
	if xz, err := exec.LookPath("xz"); err == nil {
		start = time.Now()
		cmd := exec.Command(xz, "-6", "-c", "--check=none", "-T1", path)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("xz -6: %d (%.1f%%) in %v", len(out), 100*float64(len(out))/float64(len(data)), time.Since(start))
	}
}
