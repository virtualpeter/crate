package pbzx

// Unit tests for the encoder's building blocks, each checked against an
// independent, deliberately simple reference rather than against itself.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/rand"
	"testing"
)

// TestGolden pins the exact output for fixed inputs. Any change to the
// encoder that alters its output, intended or not, fails here; an intended
// change must update these hashes in the same commit, with the reason. The
// inputs are generated in code, so the test needs no data files.
func TestGolden(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"binary", binaryLike(3<<20, 2026), "1e6603925cf1755b760734dd3ecf87453a8e9693c3c1b795010c184e2d619955"},
		{"text", textLike(1<<20, 2027), "09e76ae8a44e9e033147c3169ef268ac1858a384313274f839c4a7c544b3dfb7"},
		{"empty", nil, "e4e56855713b480e399f05955abbd69e1eb0c164e36616d7b0bc28fd78cda231"},
		{"one byte", []byte("a"), "42f704c0fcb925db1a17a95dd9427b1e4249b4d2db78a78349362aaaf48450ee"},
	} {
		sum := sha256.Sum256(compress(t, tc.data, Options{ChunkSize: 1 << 20}))
		if got := hex.EncodeToString(sum[:]); got != tc.want {
			t.Errorf("%s: output SHA-256 %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestPriceTable(t *testing.T) {
	// The integer table must agree with -16*log2(p) to within a sixteenth
	// of a bit, for the middle of each bucket.
	for i := range priceTable {
		p := float64(i<<priceReduce+(1<<priceReduce)/2) / probTotal
		want := -math.Log2(p) * (1 << priceShift)
		if diff := float64(priceTable[i]) - want; math.Abs(diff) > 1 {
			t.Errorf("priceTable[%d] = %d, -16*log2(%.4f) = %.2f", i, priceTable[i], p, want)
		}
	}
	// bitPrice agrees with price0 and price1, and a likely bit is cheaper
	// than an unlikely one.
	for p := uint16(31); p < probTotal-31; p += 7 {
		if bitPrice(p, 0) != price0(p) || bitPrice(p, 1) != price1(p) {
			t.Fatalf("bitPrice(%d) disagrees with price0/price1", p)
		}
		if p < probTotal/2-16 && price0(p) <= price1(p) || p > probTotal/2+16 && price0(p) >= price1(p) {
			t.Errorf("p=%d: price0 %d, price1 %d", p, price0(p), price1(p))
		}
	}
}

// TestRangeCoder codes random bits with random adaptive probabilities, direct
// bits and trees, and decodes them with the test decoder.
func TestRangeCoder(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	type op struct {
		kind, ctx int
		v         uint32
		n         uint
	}
	ops := make([]op, 200000)
	for i := range ops {
		kind := r.Intn(4)
		o := op{kind: kind, ctx: r.Intn(8)}
		switch kind {
		case 0: // a bit, skewed so probabilities move far from one half
			if r.Intn(10) < 8 {
				o.v = uint32(o.ctx & 1)
			} else {
				o.v = uint32(r.Intn(2))
			}
		case 1:
			o.n = uint(1 + r.Intn(26))
			o.v = r.Uint32() & (1<<o.n - 1)
		default:
			o.n = uint(1 + r.Intn(8))
			o.v = r.Uint32() & (1<<o.n - 1)
		}
		ops[i] = o
	}

	var enc rangeEncoder
	enc.reset()
	var bits [8]uint16
	var trees, rtrees [8][256]uint16
	fill(bits[:])
	for i := range trees {
		fill(trees[i][:])
		fill(rtrees[i][:])
	}
	for _, o := range ops {
		switch o.kind {
		case 0:
			enc.bit(&bits[o.ctx], o.v)
		case 1:
			enc.direct(o.v, o.n)
		case 2:
			enc.tree(trees[o.ctx][:], o.n, o.v)
		case 3:
			enc.reverseTree(rtrees[o.ctx][:], o.n, o.v)
		}
	}
	predicted := enc.size()
	enc.flush()
	if len(enc.out) != predicted {
		t.Fatalf("size() predicted %d bytes, flush wrote %d", predicted, len(enc.out))
	}

	var dec rangeDecoder
	if err := dec.init(enc.out); err != nil {
		t.Fatal(err)
	}
	fillProbs(bits[:])
	for i := range trees {
		fillProbs(trees[i][:])
		fillProbs(rtrees[i][:])
	}
	for i, o := range ops {
		var got uint32
		switch o.kind {
		case 0:
			got = dec.bit(&bits[o.ctx])
		case 1:
			got = dec.direct(int(o.n))
		case 2:
			got = dec.tree(trees[o.ctx][:], int(o.n))
		case 3:
			got = dec.reverse(rtrees[o.ctx][:], int(o.n))
		}
		if got != o.v {
			t.Fatalf("op %d (kind %d): decoded %d, coded %d", i, o.kind, got, o.v)
		}
	}
	if dec.pos != len(enc.out) || dec.code != 0 {
		t.Fatalf("decoder stopped at %d of %d with code %#x", dec.pos, len(enc.out), dec.code)
	}
}

func TestRangeCoderCarry(t *testing.T) {
	// Long runs of 1 bits at high probability of 0 drive low up against
	// 0xFF bytes, so carries must ripple through pending bytes.
	var enc rangeEncoder
	enc.reset()
	var p [2]uint16
	fill(p[:])
	var want []uint32
	for i := 0; i < 50000; i++ {
		b := uint32(0)
		if i%97 < 60 {
			b = 1
		}
		enc.bit(&p[i&1], b)
		want = append(want, b)
	}
	enc.flush()
	var dec rangeDecoder
	if err := dec.init(enc.out); err != nil {
		t.Fatal(err)
	}
	fillProbs(p[:])
	for i, w := range want {
		if got := dec.bit(&p[i&1]); got != w {
			t.Fatalf("bit %d: decoded %d, coded %d", i, got, w)
		}
	}
}

func TestPosSlot(t *testing.T) {
	// Reference: the slot whose range [base, base+2^footer) holds dist.
	slotOf := func(dist uint32) uint32 {
		for s := uint32(63); ; s-- {
			if s < 4 {
				if dist == s {
					return s
				}
				continue
			}
			footer := s>>1 - 1
			if base := (2 | s&1) << footer; dist >= base && uint64(dist) < uint64(base)+1<<footer {
				return s
			}
		}
	}
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 100000; i++ {
		d := uint32(i)
		if i >= 5000 {
			d = r.Uint32() >> uint(r.Intn(32))
		}
		if got, want := posSlot(d), slotOf(d); got != want {
			t.Fatalf("posSlot(%d) = %d, want %d", d, got, want)
		}
	}
	if posSlot(math.MaxUint32) != 63 {
		t.Fatal("largest distance is not in slot 63")
	}
}

func TestStateTransitions(t *testing.T) {
	// The table from lzma-specification.txt, "UpdateState".
	lit := [numStates]uint32{0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 4, 5}
	for s := uint32(0); s < numStates; s++ {
		after7 := s >= 7
		if litNext(s) != lit[s] ||
			matchNext(s) != map[bool]uint32{false: 7, true: 10}[after7] ||
			repNext(s) != map[bool]uint32{false: 8, true: 11}[after7] ||
			shortRepNext(s) != map[bool]uint32{false: 9, true: 11}[after7] {
			t.Errorf("state %d: transitions %d %d %d %d", s, litNext(s), matchNext(s), repNext(s), shortRepNext(s))
		}
	}
}

func TestCommonLen(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	d := make([]byte, 4096)
	for i := range d {
		d[i] = byte(r.Intn(3)) // small alphabet: long common runs
	}
	for i := 0; i < 20000; i++ {
		b := 1 + r.Intn(len(d)-1)
		a := r.Intn(b)
		limit := r.Intn(len(d) - b + 1)
		want := 0
		for want < limit && d[a+want] == d[b+want] {
			want++
		}
		if got := commonLen(d, a, b, limit); got != want {
			t.Fatalf("commonLen(%d, %d, %d) = %d, want %d", a, b, limit, got, want)
		}
	}
}

func TestVLI(t *testing.T) {
	for _, v := range []uint64{0, 1, 0x7F, 0x80, 0x3FFF, 0x4000, 1 << 32, 1<<63 - 1} {
		b := appendVLI(nil, v)
		got, n, err := readVLI(b)
		if err != nil || got != v || n != len(b) {
			t.Errorf("VLI %d: encoded %x, decoded %d/%d/%v", v, b, got, n, err)
		}
	}
}

func TestHeaders(t *testing.T) {
	// The constant headers, byte for byte, with CRCs from xz itself.
	if want := []byte{0xFD, '7', 'z', 'X', 'Z', 0, 0, 0, 0xFF, 0x12, 0xD9, 0x41}; !bytes.Equal(streamHeader, want) {
		t.Errorf("stream header %x, want %x", streamHeader, want)
	}
	if len(blockHeader) != 12 || !bytes.Equal(blockHeader[:8], []byte{0x02, 0x00, 0x21, 0x01, 0x16, 0, 0, 0}) {
		t.Errorf("block header %x", blockHeader)
	}
	if d := (2 | uint64(dictProp&1)) << (dictProp/2 + 11); d != dictSize {
		t.Errorf("dictionary property %d means %d bytes, not %d", dictProp, d, dictSize)
	}
	if lzmaProps != 0x5D {
		t.Errorf("LZMA properties byte %#x, want 0x5D (lc=3 lp=0 pb=2)", lzmaProps)
	}
}

func TestStoreUncompressed(t *testing.T) {
	for _, tc := range []struct {
		unc, comp int
		want      bool
	}{
		{100, 50, false},
		{100, 100, true},
		{100, 101, true},
		{1 << 21, maxChunkPack, false},
		{1 << 21, maxChunkPack + 1, true}, // would not fit in a chunk header
	} {
		if got := storeUncompressed(tc.unc, tc.comp); got != tc.want {
			t.Errorf("storeUncompressed(%d, %d) = %v", tc.unc, tc.comp, got)
		}
	}
}

// TestMatchFinder checks every match the finder reports against the data,
// and that it finds the longest match whenever brute force shows one exists
// within the search depth's reach on small inputs.
func TestMatchFinder(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	for round := 0; round < 40; round++ {
		n := 50 + r.Intn(400)
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(r.Intn(1 + round%4))
		}
		var f matchFinder
		f.init(data)
		var ms []match
		for pos := 0; pos < n; pos++ {
			if pos%3 == 2 {
				f.skip()
				continue
			}
			ms = f.find(ms[:0])
			best := 0
			for i, m := range ms {
				d := int(m.dist) + 1
				if d > pos {
					t.Fatalf("pos %d: distance %d before the start", pos, d)
				}
				if l := commonLen(data, pos-d, pos, n-pos); l < int(m.len) {
					t.Fatalf("pos %d: reported %d bytes at distance %d, only %d match", pos, m.len, d, l)
				}
				if i > 0 && m.len <= ms[i-1].len {
					t.Fatalf("pos %d: lengths not increasing: %v", pos, ms)
				}
				best = int(m.len)
			}
			if n-pos < 4 {
				if len(ms) != 0 {
					t.Fatalf("pos %d: matches in the last 3 bytes", pos)
				}
				continue
			}
			want := 0
			for src := 0; src < pos; src++ {
				want = max(want, commonLen(data, src, pos, min(n-pos, maxMatch)))
			}
			if want >= minMatch && best < min(want, niceLen) {
				// Only a depth cut-off may hide the longest match, and
				// these inputs are far too small to reach it.
				t.Fatalf("pos %d: best match %d, brute force %d", pos, best, want)
			}
		}
	}
}

func TestMatchFinderDictionaryLimit(t *testing.T) {
	// A short dictionary ring: matches must never reach past it.
	data := bytes.Repeat([]byte("abcdefgh"), 64)
	var f matchFinder
	f.init(data)
	f.cyclicSize = 100 // as if the dictionary were 99 bytes
	f.son = f.son[:200]
	var ms []match
	for pos := 0; pos < len(data); pos++ {
		ms = f.find(ms[:0])
		for _, m := range ms {
			if m.dist+1 >= 100 {
				t.Fatalf("pos %d: distance %d beyond the dictionary", pos, m.dist+1)
			}
		}
	}
}
