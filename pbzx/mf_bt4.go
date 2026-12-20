package pbzx

import "math/bits"

// The match finder proposes, for each position, the earlier occurrences of
// the bytes that follow it: for each length, the closest one found. The
// parser then chooses among them. It is xz's "bt4" design, described in
// XZ Utils' lz_encoder_mf.c.
//
// Every position is a node in a binary search tree that orders earlier
// positions by the strings starting at them. Searching for the current
// string walks down that tree, and the walk also re-roots the tree at the
// current position: the nodes visited are split into those whose strings
// sort below it (its left subtree) and above it (its right subtree). Each
// step therefore both finds a candidate and inserts the position, and the
// longest matches are near the root.
//
// Hash tables of the first 2, 3 and 4 bytes give the starting points: the
// most recent position with the same 2 or 3 bytes is reported directly as a
// short match, and the most recent with the same 4-byte hash is the root of
// the tree walk.

const (
	// niceLen stops a search once a match this long is found. The parser
	// takes such a match without weighing alternatives, and the finder
	// extends it to its full length, up to maxMatch.
	niceLen = 64
	// depth bounds the number of tree nodes visited per position, as in
	// xz -6. Highly repetitive data would otherwise make every search walk
	// a long path.
	depth = 16 + niceLen/2
	// hashMul is Knuth's multiplicative hashing constant, about 2^32/phi.
	hashMul = 2654435761
)

// match is one candidate: len bytes at distance dist+1 back.
type match struct {
	len  uint32
	dist uint32 // distance minus one, as LZMA codes it
}

// matchFinder works directly on the chunk being compressed, so it needs no
// sliding window or copying.
//
// Positions are stored as index+1 so that 0 marks an empty slot. son holds
// two child links per position in a ring of cyclicSize slots: son[2*slot]
// points to the subtree of strings sorting above the position's string,
// and son[2*slot+1] to those sorting below. A position's slot is reused
// cyclicSize positions later, so the ring is the dictionary: distances of
// cyclicSize or more are never reported.
type matchFinder struct {
	data       []byte
	n, cur     int    // len(data), and the next position to insert
	cyclicSize uint32 // dictionary size + 1, or less for a short chunk
	cyclicPos  uint32 // cur's slot in son
	hash4Bits  uint
	hash2      []uint32 // indexed by the first 2 bytes themselves
	hash3      []uint32 // indexed by a 16-bit hash of the first 3 bytes
	hash4      []uint32 // indexed by a hash4Bits hash of the first 4 bytes
	son        []uint32
}

// resize returns s with length n and every element zero, reusing its
// storage when it is large enough.
func resize(s []uint32, n int) []uint32 {
	if cap(s) >= n {
		s = s[:n]
		clear(s)
		return s
	}
	return make([]uint32, n)
}

// init prepares the finder for a new chunk, forgetting any previous one.
// The tables are sized for the chunk: no larger than needed for short
// chunks, and with a 4-byte hash of up to 22 bits.
func (f *matchFinder) init(data []byte) {
	f.data, f.n, f.cur, f.cyclicPos = data, len(data), 0, 0
	size := min(f.n, dictSize) + 1
	f.cyclicSize = uint32(size)
	f.hash4Bits = uint(min(max(bits.Len(uint(f.n)), 12), 22))
	f.hash2 = resize(f.hash2, 1<<16)
	f.hash3 = resize(f.hash3, 1<<16)
	f.hash4 = resize(f.hash4, 1<<f.hash4Bits)
	f.son = resize(f.son, 2*size)
}

// advance moves to the next position.
func (f *matchFinder) advance() {
	f.cur++
	f.cyclicPos++
	if f.cyclicPos == f.cyclicSize {
		f.cyclicPos = 0
	}
}

// hashes returns the 2-byte value and the 3- and 4-byte hashes of d[:4].
func (f *matchFinder) hashes(d []byte) (v2, h3, h4 uint32) {
	v2 = uint32(d[0]) | uint32(d[1])<<8
	v3 := v2 | uint32(d[2])<<16
	v4 := v3 | uint32(d[3])<<24
	return v2, (v3 * hashMul) >> 16, (v4 * hashMul) >> (32 - f.hash4Bits)
}

// find inserts the current position and appends the matches found there to
// out, each longer than the one before. A match that reaches niceLen is
// extended to its full length. The last 3 positions of the chunk, too short
// for the hashes, are passed over without matches.
func (f *matchFinder) find(out []match) []match {
	cur := f.cur
	avail := f.n - cur
	if avail < 4 {
		f.advance()
		return out
	}
	data := f.data
	d := data[cur:]
	pos := uint32(cur + 1)
	lenLimit := min(niceLen, avail)

	v2, h3, h4 := f.hashes(d)
	c2, c3, curMatch := f.hash2[v2], f.hash3[h3], f.hash4[h4]
	f.hash2[v2], f.hash3[h3], f.hash4[h4] = pos, pos, pos

	// The 2-byte table is indexed by the bytes themselves, so any entry
	// within the dictionary is a real match. The 3-byte table is hashed, so
	// its candidate is checked.
	var maxLen, delta2 uint32
	if c2 != 0 {
		if delta2 = pos - c2; delta2 < f.cyclicSize {
			out = append(out, match{2, delta2 - 1})
			maxLen = 2
		}
	}
	if c3 != 0 {
		if delta3 := pos - c3; delta3 < f.cyclicSize && (maxLen == 0 || delta3 != delta2) {
			cand := data[cur-int(delta3):]
			if cand[0] == d[0] && cand[1] == d[1] && cand[2] == d[2] {
				out = append(out, match{3, delta3 - 1})
				maxLen = 3
			}
		}
	}
	// The closest short match may be longer than 2 or 3 bytes.
	if k := len(out); k > 0 {
		cand := data[cur-int(out[k-1].dist)-1:]
		l := int(out[k-1].len)
		for l < lenLimit && cand[l] == d[l] {
			l++
		}
		out[k-1].len = uint32(l)
		maxLen = uint32(l)
	}

	out = f.search(out, d, pos, lenLimit, curMatch, maxLen, true)
	f.advance()

	if k := len(out); k > 0 && int(out[k-1].len) == niceLen && avail > niceLen {
		limit := min(avail, maxMatch)
		out[k-1].len = uint32(niceLen + commonLen(data, cur-int(out[k-1].dist)-1+niceLen, cur+niceLen, limit-niceLen))
	}
	return out
}

// skip inserts the current position without collecting matches. The parser
// uses it for the bytes inside a match it has chosen.
func (f *matchFinder) skip() {
	cur := f.cur
	avail := f.n - cur
	if avail < 4 {
		f.advance()
		return
	}
	d := f.data[cur:]
	pos := uint32(cur + 1)
	v2, h3, h4 := f.hashes(d)
	curMatch := f.hash4[h4]
	f.hash2[v2], f.hash3[h3], f.hash4[h4] = pos, pos, pos
	f.search(nil, d, pos, min(niceLen, avail), curMatch, 0, false)
	f.advance()
}

// search walks the tree from curMatch, the newest position with the same
// 4-byte hash, and rebuilds it with the current position (pos, whose bytes
// are d) as the root. With record set, it appends each candidate longer
// than maxLen to out.
//
// ptr1 is the link where the next node sorting below d is attached and ptr0
// where the next node sorting above it is attached; both start as the new
// root's own links. len1 and len0 are the lengths those nodes are already
// known to share with d, so comparing a candidate can start at the smaller
// of the two: everything between the two bounds shares at least that much.
func (f *matchFinder) search(out []match, d []byte, pos uint32, lenLimit int, curMatch, maxLen uint32, record bool) []match {
	son := f.son
	cyc := f.cyclicSize
	cp := f.cyclicPos
	cur := int(pos) - 1
	ptr1 := cp << 1
	ptr0 := ptr1 + 1
	len0, len1 := 0, 0
	budget := depth
	for {
		if curMatch == 0 || budget == 0 {
			son[ptr0], son[ptr1] = 0, 0
			return out
		}
		budget--
		delta := pos - curMatch
		if delta >= cyc {
			// Beyond the dictionary: its slot has been reused.
			son[ptr0], son[ptr1] = 0, 0
			return out
		}
		// The candidate's slot, delta places back around the ring.
		pair := cp - delta
		if delta > cp {
			pair += cyc
		}
		pair <<= 1
		cand := f.data[cur-int(delta):]
		l := min(len0, len1)
		if cand[l] == d[l] {
			for l++; l < lenLimit && cand[l] == d[l]; l++ {
			}
			if record && uint32(l) > maxLen {
				maxLen = uint32(l)
				out = append(out, match{maxLen, delta - 1})
			}
			if l == lenLimit {
				// The candidate matches as far as we look, so the new
				// root replaces it and inherits its subtrees.
				son[ptr1], son[ptr0] = son[pair], son[pair+1]
				return out
			}
		}
		if cand[l] < d[l] {
			// The candidate sorts below: attach it there and continue
			// into its subtree of larger strings.
			son[ptr1] = curMatch
			ptr1 = pair + 1
			curMatch = son[ptr1]
			len1 = l
		} else {
			son[ptr0] = curMatch
			ptr0 = pair
			curMatch = son[ptr0]
			len0 = l
		}
	}
}
