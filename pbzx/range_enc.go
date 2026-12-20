package pbzx

// The LZMA range coder.
//
// A range coder is an arithmetic coder working on whole bytes. The encoder
// keeps an interval [low, low+rng) and narrows it for each bit in proportion
// to that bit's probability, so a likely bit costs well under one output
// bit. Whenever rng drops below 2^24 the top byte of low is settled and
// shifted out. Reference: lzma-specification.txt in the LZMA SDK, "The range
// decoder", which this mirrors in reverse.
//
// Each probability is an 11-bit estimate, out of 2048, that the next bit is
// 0. After coding a bit, the estimate moves 1/32 of the remaining distance
// towards the bit just seen (the "moveBits" adaptation).
const (
	probBits  = 11
	probTotal = 1 << probBits // 2048: probability 1.0
	probInit  = probTotal / 2 // every model starts at probability one half
	moveBits  = 5             // adaptation speed: 1/32 of the error per bit
	topValue  = 1 << 24       // renormalise when rng falls below this
)

// rangeEncoder writes one range-coded stream into out.
//
// low is 33 bits wide in practice: bit 32 holds a carry that has not yet
// been propagated into the bytes already settled. Settled bytes wait in
// cache (one byte) plus cacheSize-1 pending 0xFF bytes, because a later
// carry would turn them into 0x00 and increment the byte before them.
type rangeEncoder struct {
	low       uint64
	rng       uint32
	cache     byte
	cacheSize int
	out       []byte
}

// reset starts a new range-coded stream, reusing the output buffer. The
// initial cache byte is the 0 that every LZMA range-coded stream begins
// with, and that decoders check.
func (rc *rangeEncoder) reset() {
	rc.low = 0
	rc.rng = 0xFFFFFFFF
	rc.cache = 0
	rc.cacheSize = 1
	rc.out = rc.out[:0]
}

// shiftLow settles the top byte of the 32-bit low value.
//
// If that byte is 0xFF and there is no carry, it cannot be written yet: a
// future carry would change it. It is counted in cacheSize instead. Once the
// byte is not 0xFF, or a carry has appeared, the cached byte plus the carry
// and every pending 0xFF (each plus the carry, so 0xFF or 0x00) are written.
func (rc *rangeEncoder) shiftLow() {
	if uint32(rc.low) < 0xFF000000 || rc.low>>32 != 0 {
		carry := byte(rc.low >> 32)
		temp := rc.cache
		for {
			rc.out = append(rc.out, temp+carry)
			temp = 0xFF
			rc.cacheSize--
			if rc.cacheSize == 0 {
				break
			}
		}
		rc.cache = byte(uint32(rc.low) >> 24)
	}
	rc.cacheSize++
	rc.low = uint64(uint32(rc.low)&0x00FFFFFF) << 8
}

// size is the exact length the stream will have after flush: the bytes
// written, the cached and pending bytes, and the four bytes of low.
func (rc *rangeEncoder) size() int {
	return len(rc.out) + rc.cacheSize + 4
}

// flush writes out all of low. Five shifts settle the cache byte and the
// four bytes of low, so a decoder can read the stream to its last bit.
func (rc *rangeEncoder) flush() {
	for i := 0; i < 5; i++ {
		rc.shiftLow()
	}
}

// bit codes b (0 or 1) with the adaptive probability *p and updates *p.
// A 0 keeps the bottom part of the interval, sized by the probability of a
// 0; a 1 keeps the rest.
func (rc *rangeEncoder) bit(p *uint16, b uint32) {
	bound := (rc.rng >> probBits) * uint32(*p)
	if b == 0 {
		rc.rng = bound
		*p += (probTotal - *p) >> moveBits
	} else {
		rc.low += uint64(bound)
		rc.rng -= bound
		*p -= *p >> moveBits
	}
	if rc.rng < topValue {
		rc.rng <<= 8
		rc.shiftLow()
	}
}

// direct writes the low n bits of v, most significant first, each with a
// fixed probability of one half. LZMA uses these for the middle bits of
// large distances, which are close to random.
func (rc *rangeEncoder) direct(v uint32, n uint) {
	for i := int(n) - 1; i >= 0; i-- {
		rc.rng >>= 1
		if (v>>uint(i))&1 != 0 {
			rc.low += uint64(rc.rng)
		}
		if rc.rng < topValue {
			rc.rng <<= 8
			rc.shiftLow()
		}
	}
}

// tree writes an n-bit symbol, most significant bit first, through a binary
// tree of probabilities. probs[1] is the root and node m has children 2m
// and 2m+1, so each bit is coded in the context of the bits before it.
// probs must hold at least 1<<n entries; probs[0] is unused.
func (rc *rangeEncoder) tree(probs []uint16, n uint, sym uint32) {
	m := uint32(1)
	for i := int(n) - 1; i >= 0; i-- {
		b := (sym >> uint(i)) & 1
		rc.bit(&probs[m], b)
		m = m<<1 | b
	}
}

// reverseTree is tree with the bits taken least significant first, as LZMA
// codes the low bits of distances.
func (rc *rangeEncoder) reverseTree(probs []uint16, n uint, sym uint32) {
	m := uint32(1)
	for i := uint(0); i < n; i++ {
		b := sym & 1
		sym >>= 1
		rc.bit(&probs[m], b)
		m = m<<1 | b
	}
}

// Prices estimate how many output bits a choice would cost, so the parser
// can compare ways of coding the same bytes. They are in units of 1/16 bit
// (priceShift). The table has one entry per 16 probability values
// (priceReduce): priceTable[p>>4] is about -log2(p/2048) * 16, the price of
// coding a 0 when its probability is p.
const (
	priceShift  = 4
	priceReduce = 4
)

// priceTable is computed with the LZMA SDK's integer method rather than
// math.Log2, so it is exact and identical on every platform: the encoder's
// output must not depend on floating point.
//
// For the midpoint w of each probability bucket, w is squared priceShift (4)
// times, giving w^16, while bits shifted out to keep it below 2^16 are
// counted. About 15 bits remain, so count ≈ 16*log2(w) - 15, and
// 16*11 - 15 - count ≈ -16*log2(w/2048): the price in sixteenths of a bit.
var priceTable = func() (t [probTotal >> priceReduce]uint32) {
	for i := (1 << priceReduce) / 2; i < probTotal; i += 1 << priceReduce {
		w := uint32(i)
		var count uint32
		for j := 0; j < priceShift; j++ {
			w *= w
			count <<= 1
			for w >= 1<<16 {
				w >>= 1
				count++
			}
		}
		t[i>>priceReduce] = probBits<<priceShift - 15 - count
	}
	return
}()

// bitPrice is the price of coding b with probability p. A 1 costs what a 0
// would at the complementary probability; XOR with 2047 when b is 1 picks
// that entry without a branch.
func bitPrice(p uint16, b uint32) uint32 {
	return priceTable[(uint32(p)^((0-b)&(probTotal-1)))>>priceReduce]
}

// price0 and price1 are bitPrice for a constant bit.
func price0(p uint16) uint32 { return priceTable[p>>priceReduce] }
func price1(p uint16) uint32 { return priceTable[(p^(probTotal-1))>>priceReduce] }

// treePrice is the price of tree(probs, n, sym), without coding anything.
func treePrice(probs []uint16, n uint, sym uint32) uint32 {
	var price uint32
	m := uint32(1)
	for i := int(n) - 1; i >= 0; i-- {
		b := (sym >> uint(i)) & 1
		price += bitPrice(probs[m], b)
		m = m<<1 | b
	}
	return price
}

// reverseTreePrice is the price of reverseTree(probs, n, sym).
func reverseTreePrice(probs []uint16, n uint, sym uint32) uint32 {
	var price uint32
	m := uint32(1)
	for i := uint(0); i < n; i++ {
		b := sym & 1
		sym >>= 1
		price += bitPrice(probs[m], b)
		m = m<<1 | b
	}
	return price
}
