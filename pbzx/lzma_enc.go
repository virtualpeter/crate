package pbzx

import (
	"encoding/binary"
	"math/bits"
)

// The LZMA model and the LZMA2 framing around it.
//
// LZMA codes a byte stream as a sequence of symbols:
//
//	literal    one byte
//	match      a length and a new distance back into the data
//	rep        a length and one of the four most recent distances
//	short rep  one byte at the most recent distance
//
// Every decision bit is range-coded with an adaptive probability chosen by
// context: the state (what kinds of symbol came recently), the low bits of
// the position, and for literals the previous byte. Reference:
// lzma-specification.txt in the LZMA SDK. Distances here are stored minus
// one, as LZMA codes them: dist 0 means the previous byte.

// LZMA parameters. pkgbuild's chunks use xz's defaults, lc=3 lp=0 pb=2.
const (
	lc = 3 // literal context: the top 3 bits of the previous byte
	lp = 0 // literal position bits
	pb = 2 // position bits for the other contexts

	// lzmaProps is the properties byte of an LZMA2 chunk: (pb*5+lp)*9+lc.
	lzmaProps    = (pb*5+lp)*9 + lc
	numStates    = 12
	numPosStates = 1 << pb
	posStateMask = numPosStates - 1

	minMatch = 2   // the shortest match or rep
	maxMatch = 273 // the longest: 2 + 8 + 8 + 255 through the length coder

	// Distance slots are chosen in four contexts, by match length 2, 3, 4
	// and 5 or more.
	numLenStates = 4
	// Slots below endPosModelIndex code all of their low bits with
	// probability trees (posSpecial). From this slot on, the middle bits
	// are direct and only the lowest alignBits use a tree (align).
	endPosModelIndex = 14
	// fullDistances is the first distance in slot endPosModelIndex: 128.
	// Prices for every distance below it are tabulated.
	fullDistances = 1 << (endPosModelIndex >> 1)
	alignBits     = 4
	alignSize     = 1 << alignBits
	// literalSize is the probability count per literal context: a 256-leaf
	// tree for plain literals plus two more for literals coded against the
	// byte at the last match distance (see encodeLiteral).
	literalSize = 0x300

	// LZMA2 limits for one LZMA chunk: the sizes are stored minus one in
	// 21 and 16 bits.
	maxChunkUnc  = 1 << 21
	maxChunkPack = 1 << 16
	// One parse can add up to optsSize bytes of input. Starting a parse
	// only while this much compressed space remains keeps a chunk within
	// maxChunkPack for any data LZMA can compress. Data that does not fit
	// is stored uncompressed instead (see encodeLZMA2), so the limit is
	// never exceeded either way.
	packReserve = 1 + 2*optsSize

	// Length price tables are rebuilt after this many uses, as in xz.
	lenPriceRefresh = 64
)

// lenModel holds the probabilities of the length coder. A length l is
// coded as l-2: 0-7 in a 3-bit tree per position state (low), 8-15 in
// another (mid), and 16-271 in one 8-bit tree (high); choice and choice2
// select the range.
type lenModel struct {
	choice, choice2 uint16
	low             [numPosStates][8]uint16
	mid             [numPosStates][8]uint16
	high            [256]uint16
}

// fill sets every probability to one half.
func fill(s []uint16) {
	for i := range s {
		s[i] = probInit
	}
}

func (l *lenModel) reset() {
	l.choice, l.choice2 = probInit, probInit
	for i := range l.low {
		fill(l.low[i][:])
		fill(l.mid[i][:])
	}
	fill(l.high[:])
}

// model holds every adaptive probability of the LZMA coder. Indexes that
// combine the state and position state use state<<4 | posState.
type model struct {
	isMatch    [numStates << 4]uint16 // literal (0) or any match (1)
	isRep      [numStates]uint16      // new distance (0) or a repeat (1)
	isRepG0    [numStates]uint16      // repeat 0 (0) or repeat 1-3 (1)
	isRepG1    [numStates]uint16      // repeat 1 (0) or repeat 2-3 (1)
	isRepG2    [numStates]uint16      // repeat 2 (0) or repeat 3 (1)
	isRep0Long [numStates << 4]uint16 // short rep (0) or rep 0 with a length (1)
	posSlot    [numLenStates][64]uint16
	// posSpecial holds the reverse trees for the low bits of slots 4-13.
	// The tree for a slot starts at base-slot, where base is the slot's
	// first distance; the trees do not overlap.
	posSpecial [fullDistances - endPosModelIndex + 1]uint16
	align      [alignSize]uint16
	len        lenModel
	repLen     lenModel
	literal    [literalSize << (lc + lp)]uint16
}

func (m *model) reset() {
	fill(m.isMatch[:])
	fill(m.isRep[:])
	fill(m.isRepG0[:])
	fill(m.isRepG1[:])
	fill(m.isRepG2[:])
	fill(m.isRep0Long[:])
	for i := range m.posSlot {
		fill(m.posSlot[i][:])
	}
	fill(m.posSpecial[:])
	fill(m.align[:])
	m.len.reset()
	m.repLen.reset()
	fill(m.literal[:])
}

// lenPrices caches the price of every match length for each position state.
// price[ps][l-minMatch] is the cost of coding length l. A position state's
// table is rebuilt after lenPriceRefresh lengths have been coded in it.
type lenPrices struct {
	price   [numPosStates][maxMatch - minMatch + 1]uint32
	counter [numPosStates]int
}

// update rebuilds the table for one position state from the model.
func (p *lenPrices) update(l *lenModel, posState int) {
	c0, c1 := price0(l.choice), price1(l.choice)
	a0, a1 := c1+price0(l.choice2), c1+price1(l.choice2)
	t := &p.price[posState]
	for i := uint32(0); i < 8; i++ {
		t[i] = c0 + treePrice(l.low[posState][:], 3, i)
		t[8+i] = a0 + treePrice(l.mid[posState][:], 3, i)
	}
	for i := uint32(0); i < 256; i++ {
		t[16+i] = a1 + treePrice(l.high[:], 8, i)
	}
	p.counter[posState] = lenPriceRefresh
}

// The state is one of 12 values remembering the kinds of the last few
// symbols. States 0-6 follow a literal, 7-11 a match or repeat. These are
// the transitions after each kind of symbol (lzma-specification.txt,
// "UpdateState").
func litNext(s uint32) uint32 {
	switch {
	case s < 4:
		return 0
	case s < 10:
		return s - 3
	}
	return s - 6
}

func matchNext(s uint32) uint32 {
	if s < 7 {
		return 7
	}
	return 10
}

func repNext(s uint32) uint32 {
	if s < 7 {
		return 8
	}
	return 11
}

func shortRepNext(s uint32) uint32 {
	if s < 7 {
		return 9
	}
	return 11
}

// posSlot is the slot of a distance (minus one): distances 0-3 are their
// own slots, and above that the slot is twice the position of the top bit
// plus the bit below it. Slot s covers distances from
// (2 | s&1) << (s/2 - 1), with s/2 - 1 further bits.
func posSlot(dist uint32) uint32 {
	if dist < 4 {
		return dist
	}
	n := uint32(bits.Len32(dist)) - 1
	return n<<1 | (dist>>(n-1))&1
}

// lenState is the distance-slot context for a match length.
func lenState(length int) int { return min(length-minMatch, numLenStates-1) }

// commonLen returns how many bytes match between d[a:] and d[b:], at most
// limit. The caller guarantees a < b and b+limit <= len(d). It compares
// eight bytes at a time; the first differing bit's position locates the
// first differing byte.
func commonLen(d []byte, a, b, limit int) int {
	n := 0
	for n+8 <= limit {
		x := binary.LittleEndian.Uint64(d[a+n:]) ^ binary.LittleEndian.Uint64(d[b+n:])
		if x != 0 {
			return n + bits.TrailingZeros64(x)>>3
		}
		n += 8
	}
	for n < limit && d[a+n] == d[b+n] {
		n++
	}
	return n
}

// encoder compresses one buffer to LZMA2. It holds the match finder, the
// probability model and the price tables, about 80 MiB in all, and is
// reused between chunks; init clears everything a previous chunk left.
type encoder struct {
	data []byte // the chunk being compressed
	n    int    // len(data)
	pos  int    // the next byte to code

	mf matchFinder
	rc rangeEncoder
	m  model

	state uint32    // the LZMA state, 0-11
	reps  [4]uint32 // the four most recent distances, most recent first

	// Price tables, refreshed as the model adapts. slotPrice and distPrice
	// are rebuilt every 128 matches (matchCount), alignPrice every 16 uses
	// of the align tree (alignCount).
	lenP, repLenP lenPrices
	slotPrice     [numLenStates][64]uint32
	distPrice     [numLenStates][fullDistances]uint32
	alignPrice    [alignSize]uint32
	matchCount    int
	alignCount    int

	// Parser state; see optimum.go.
	opts    []node
	path    []symbol
	matches []match
	cached  bool // matches holds the result for pos, found by the last parse

	// LZMA2 framing state: what the next LZMA chunk header must announce.
	needDictReset  bool
	needProps      bool
	needStateReset bool
}

func newEncoder() *encoder {
	return &encoder{opts: make([]node, optsSize)}
}

// init prepares the encoder for a new chunk, independent of any before it.
func (e *encoder) init(src []byte) {
	e.data, e.n, e.pos = src, len(src), 0
	e.mf.init(src)
	e.cached = false
	e.needDictReset, e.needProps, e.needStateReset = true, true, false
	e.resetModel()
}

// resetModel restores the initial probabilities, state and repeat distances,
// which is what an LZMA2 state reset does in the decoder.
func (e *encoder) resetModel() {
	e.m.reset()
	e.state = 0
	e.reps = [4]uint32{}
	for ps := 0; ps < numPosStates; ps++ {
		e.lenP.update(&e.m.len, ps)
		e.repLenP.update(&e.m.repLen, ps)
	}
	e.fillDistPrices()
	e.fillAlignPrices()
}

// fillDistPrices rebuilds the price of every slot, and of every distance
// below fullDistances (slot plus its posSpecial bits), per length state.
func (e *encoder) fillDistPrices() {
	for ls := 0; ls < numLenStates; ls++ {
		slots := e.m.posSlot[ls][:]
		for s := uint32(0); s < 64; s++ {
			e.slotPrice[ls][s] = treePrice(slots, 6, s)
		}
		for d := uint32(0); d < fullDistances; d++ {
			if d < 4 {
				e.distPrice[ls][d] = e.slotPrice[ls][d]
				continue
			}
			slot := posSlot(d)
			footer := uint(slot>>1) - 1
			base := (2 | slot&1) << footer
			e.distPrice[ls][d] = e.slotPrice[ls][slot] +
				reverseTreePrice(e.m.posSpecial[base-slot:], footer, d-base)
		}
	}
	e.matchCount = 0
}

// fillAlignPrices rebuilds the price of each value of the align tree.
func (e *encoder) fillAlignPrices() {
	for i := uint32(0); i < alignSize; i++ {
		e.alignPrice[i] = reverseTreePrice(e.m.align[:], alignBits, i)
	}
	e.alignCount = 0
}

// distPriceOf is the price of coding dist after a match of length state ls.
// Above the table, it is the slot, the direct bits at exactly one bit each
// (1<<priceShift), and the align bits.
func (e *encoder) distPriceOf(dist uint32, ls int) uint32 {
	if dist < fullDistances {
		return e.distPrice[ls][dist]
	}
	slot := posSlot(dist)
	directBits := slot>>1 - 1 - alignBits
	return e.slotPrice[ls][slot] + directBits<<priceShift + e.alignPrice[dist&(alignSize-1)]
}

// literalProbs returns the probabilities for the literal at pos, chosen by
// the top lc bits of the previous byte (0 at the start of the chunk).
func (e *encoder) literalProbs(pos int) []uint16 {
	var prev uint32
	if pos > 0 {
		prev = uint32(e.data[pos-1])
	}
	base := literalSize * (prev >> (8 - lc))
	return e.m.literal[base : base+literalSize]
}

// literalPrice prices a plain literal: eight bits through the 256-leaf tree.
// s carries a leading 1 bit; s>>8 is the tree node and (s>>7)&1 the bit.
func literalPrice(probs []uint16, sym uint32) uint32 {
	var price uint32
	for s := sym | 0x100; s < 0x10000; s <<= 1 {
		price += bitPrice(probs[s>>8], (s>>7)&1)
	}
	return price
}

// literalPriceMatched prices a literal coded against matchByte, the byte at
// the last match distance, as LZMA does right after a match. While the bits
// agree with matchByte's, they use one of the two extra trees, picked by
// matchByte's bit; offs becomes 0 at the first difference, after which the
// plain tree is used.
func literalPriceMatched(probs []uint16, sym, matchByte uint32) uint32 {
	var price uint32
	offs := uint32(0x100)
	for s := sym | 0x100; s < 0x10000; {
		matchByte <<= 1
		price += bitPrice(probs[offs+(matchByte&offs)+(s>>8)], (s>>7)&1)
		s <<= 1
		offs &= ^(matchByte ^ s)
	}
	return price
}

// repIdxPrice is the price of selecting repeat distance i (for a rep with a
// length, not a short rep), after the isMatch and isRep bits.
func (e *encoder) repIdxPrice(i int, st, posState uint32) uint32 {
	m := &e.m
	if i == 0 {
		return price0(m.isRepG0[st]) + price1(m.isRep0Long[st<<4|posState])
	}
	p := price1(m.isRepG0[st])
	if i == 1 {
		return p + price0(m.isRepG1[st])
	}
	return p + price1(m.isRepG1[st]) + bitPrice(m.isRepG2[st], uint32(i-2))
}

// encodeLiteral codes the byte at pos as a literal. After a match (state 7
// or more) it is coded against the byte at the last distance; see
// literalPriceMatched.
func (e *encoder) encodeLiteral() {
	pos := e.pos
	posState := uint32(pos & posStateMask)
	m := &e.m
	e.rc.bit(&m.isMatch[e.state<<4|posState], 0)
	probs := e.literalProbs(pos)
	sym := uint32(e.data[pos])
	if e.state < 7 {
		for s := sym | 0x100; s < 0x10000; s <<= 1 {
			e.rc.bit(&probs[s>>8], (s>>7)&1)
		}
	} else {
		matchByte := uint32(e.data[pos-int(e.reps[0])-1])
		offs := uint32(0x100)
		for s := sym | 0x100; s < 0x10000; {
			matchByte <<= 1
			e.rc.bit(&probs[offs+(matchByte&offs)+(s>>8)], (s>>7)&1)
			s <<= 1
			offs &= ^(matchByte ^ s)
		}
	}
	e.state = litNext(e.state)
	e.pos++
}

// encodeLen codes a match length with model l (see lenModel) and counts
// the use towards refreshing its price table p.
func (e *encoder) encodeLen(l *lenModel, p *lenPrices, length int, posState uint32) {
	v := uint32(length - minMatch)
	switch {
	case v < 8:
		e.rc.bit(&l.choice, 0)
		e.rc.tree(l.low[posState][:], 3, v)
	case v < 16:
		e.rc.bit(&l.choice, 1)
		e.rc.bit(&l.choice2, 0)
		e.rc.tree(l.mid[posState][:], 3, v-8)
	default:
		e.rc.bit(&l.choice, 1)
		e.rc.bit(&l.choice2, 1)
		e.rc.tree(l.high[:], 8, v-16)
	}
	p.counter[posState]--
	if p.counter[posState] == 0 {
		p.update(l, int(posState))
	}
}

// encodeShortRep codes one byte copied from the most recent distance.
func (e *encoder) encodeShortRep() {
	posState := uint32(e.pos & posStateMask)
	m := &e.m
	st := e.state
	e.rc.bit(&m.isMatch[st<<4|posState], 1)
	e.rc.bit(&m.isRep[st], 1)
	e.rc.bit(&m.isRepG0[st], 0)
	e.rc.bit(&m.isRep0Long[st<<4|posState], 0)
	e.state = shortRepNext(st)
	e.pos++
}

// encodeRep codes length bytes copied from repeat distance idx (0-3). The
// distance used moves to the front of the list.
func (e *encoder) encodeRep(idx, length int) {
	posState := uint32(e.pos & posStateMask)
	m := &e.m
	st := e.state
	e.rc.bit(&m.isMatch[st<<4|posState], 1)
	e.rc.bit(&m.isRep[st], 1)
	if idx == 0 {
		e.rc.bit(&m.isRepG0[st], 0)
		e.rc.bit(&m.isRep0Long[st<<4|posState], 1)
	} else {
		e.rc.bit(&m.isRepG0[st], 1)
		if idx == 1 {
			e.rc.bit(&m.isRepG1[st], 0)
		} else {
			e.rc.bit(&m.isRepG1[st], 1)
			e.rc.bit(&m.isRepG2[st], uint32(idx-2))
		}
		d := e.reps[idx]
		for j := idx; j > 0; j-- {
			e.reps[j] = e.reps[j-1]
		}
		e.reps[0] = d
	}
	e.encodeLen(&m.repLen, &e.repLenP, length, posState)
	e.state = repNext(st)
	e.pos += length
}

// encodeMatch codes length bytes copied from a new distance: the length,
// the distance's slot, then its remaining bits (see posSlot). The distance
// becomes repeat 0.
func (e *encoder) encodeMatch(length int, dist uint32) {
	posState := uint32(e.pos & posStateMask)
	m := &e.m
	st := e.state
	e.rc.bit(&m.isMatch[st<<4|posState], 1)
	e.rc.bit(&m.isRep[st], 0)
	e.encodeLen(&m.len, &e.lenP, length, posState)

	slot := posSlot(dist)
	e.rc.tree(m.posSlot[lenState(length)][:], 6, slot)
	if slot >= 4 {
		footer := uint(slot>>1) - 1 // bits below the slot's top two
		base := (2 | slot&1) << footer
		if slot < endPosModelIndex {
			e.rc.reverseTree(m.posSpecial[base-slot:], footer, dist-base)
		} else {
			e.rc.direct((dist-base)>>alignBits, footer-alignBits)
			e.rc.reverseTree(m.align[:], alignBits, (dist-base)&(alignSize-1))
			e.alignCount++
		}
	}
	e.matchCount++
	e.reps = [4]uint32{dist, e.reps[0], e.reps[1], e.reps[2]}
	e.state = matchNext(st)
	e.pos += length
}

// encodeLZMA2 appends src to dst as an LZMA2 stream, ending with the
// end-of-stream byte 0x00.
//
// LZMA2 splits the LZMA stream into chunks of at most 2 MiB of input and
// 64 KiB of output, each with a header. The range coder is restarted for
// every chunk but the dictionary, and normally the model, carry over. A
// span that LZMA would not shrink, or that would not fit in one chunk, is
// stored as uncompressed chunks instead. The decoder's model never sees
// those bytes, so the encoder's is reset to match, and the next LZMA chunk
// announces a state reset.
//
// Chunk header (control byte, then big-endian sizes minus one):
//
//	0x00                       end of stream
//	0x01 size(2)               uncompressed, resetting the dictionary
//	0x02 size(2)               uncompressed
//	0x80|u>>16 u(2) c(2)       LZMA, continuing
//	0xA0|u>>16 u(2) c(2)       LZMA, state reset
//	0xC0|u>>16 u(2) c(2) prop  LZMA, state reset and new properties
//	0xE0|u>>16 u(2) c(2) prop  LZMA, all of that and a dictionary reset
func (e *encoder) encodeLZMA2(dst, src []byte) []byte {
	e.init(src)
	for e.pos < e.n {
		start := e.pos
		e.rc.reset()
		// Each encodePath codes at most optsSize-1 bytes, or one match of
		// up to maxMatch, so these bounds keep the chunk within its limits.
		for e.pos < e.n &&
			e.pos-start < maxChunkUnc-optsSize-maxMatch &&
			e.rc.size() < maxChunkPack-packReserve {
			e.encodePath()
		}
		e.rc.flush()
		unc, comp := e.pos-start, len(e.rc.out)
		if storeUncompressed(unc, comp) {
			dst = e.appendUncompressed(dst, src[start:e.pos])
			e.resetModel()
			e.needStateReset = true
			continue
		}
		var control byte
		switch {
		case e.needProps && e.needDictReset:
			control = 0xE0
		case e.needProps:
			control = 0xC0
		case e.needStateReset:
			control = 0xA0
		default:
			control = 0x80
		}
		u, c := unc-1, comp-1
		dst = append(dst, control|byte(u>>16), byte(u>>8), byte(u), byte(c>>8), byte(c))
		if e.needProps {
			dst = append(dst, lzmaProps)
		}
		dst = append(dst, e.rc.out...)
		e.needDictReset, e.needProps, e.needStateReset = false, false, false
	}
	return append(dst, 0x00)
}

// storeUncompressed reports whether a span of unc bytes that LZMA coded in
// comp bytes is better stored as it is: LZMA did not shrink it, or the
// result does not fit in one LZMA2 chunk.
func storeUncompressed(unc, comp int) bool {
	return comp >= unc || comp > maxChunkPack
}

// appendUncompressed writes data as uncompressed LZMA2 chunks of at most
// 64 KiB. The first chunk of a stream resets the dictionary (control 1).
// After an uncompressed chunk the decoder still expects new properties if
// none were sent yet, which needProps keeps track of.
func (e *encoder) appendUncompressed(dst, data []byte) []byte {
	for len(data) > 0 {
		n := min(len(data), maxChunkPack)
		control := byte(2)
		if e.needDictReset {
			control = 1
			e.needDictReset = false
		}
		dst = append(dst, control, byte((n-1)>>8), byte(n-1))
		dst = append(dst, data[:n]...)
		data = data[n:]
	}
	return dst
}
