package pbzx

// The optimal parser. Instead of taking the longest match at each position
// ("greedy" parsing), it prices every way of coding the next stretch of
// bytes with the encoder's current probabilities and codes the cheapest, as
// xz -6 and the LZMA SDK's normal mode do.
//
// It is a shortest-path search over positions. Node i stands for "the first
// i bytes from the parse start are coded" and records the cheapest price
// found for reaching it, the symbol that did, and the LZMA state and repeat
// distances that path leaves behind (they affect what later symbols cost).
// Every symbol moves forward, so expanding nodes in order 0, 1, 2, ... makes
// each node's price final by the time it is expanded. The search ends at the
// first node no longer reachable from an unexpanded one, which every path
// passes through, and the chosen symbols are read back from there.
//
// This is a heuristic in two ways, both shared with xz: a node keeps only
// its cheapest path, though a dearer one might leave a better state, and
// prices come from tables refreshed periodically rather than after every
// symbol. Either can only cost compression, never correctness: whatever the
// parser chooses, the symbols are coded exactly.

const (
	// optsSize bounds how many bytes one parse covers.
	optsSize = 4096
	// infPrice marks an unreached node. Real prices stay far below it.
	infPrice = 0x0FFFFFFF
)

// The kinds of symbol; see lzma_enc.go.
const (
	kindLit uint8 = iota
	kindShortRep
	kindRep
	kindMatch
)

// node is the cheapest known way to reach a position in the parse.
type node struct {
	price uint32
	prev  int32     // the node this symbol starts from
	dist  uint32    // match distance, or the repeat index for kindRep
	reps  [4]uint32 // repeat distances after the symbol
	state uint8     // LZMA state after the symbol
	kind  uint8
}

// symbol is one step of the chosen path. length is in bytes; dist is the
// match distance or, for kindRep, the repeat index.
type symbol struct {
	kind   uint8
	length uint32
	dist   uint32
}

// encodePath parses the next stretch of input and codes it. The distance and
// align price tables are refreshed first if enough matches have changed the
// model, at the intervals xz uses.
func (e *encoder) encodePath() {
	if e.matchCount >= 128 {
		e.fillDistPrices()
	}
	if e.alignCount >= 16 {
		e.fillAlignPrices()
	}
	e.parse()
	for _, s := range e.path {
		switch s.kind {
		case kindLit:
			e.encodeLiteral()
		case kindShortRep:
			e.encodeShortRep()
		case kindRep:
			e.encodeRep(int(s.dist), int(s.length))
		default:
			e.encodeMatch(int(s.length), s.dist)
		}
	}
}

// skipMatchFinder moves the match finder past the bytes a long match covers.
func (e *encoder) skipMatchFinder(n int) {
	for ; n > 0; n-- {
		e.mf.skip()
	}
}

// parse chooses the symbols for the bytes from e.pos and leaves them in
// e.path, in order. It advances the match finder past every byte the path
// covers, so the finder is always at e.pos, or one past it when the
// matches for e.pos are already cached.
func (e *encoder) parse() {
	e.path = e.path[:0]
	p0 := e.pos
	if e.mf.cur != p0 && !(e.cached && e.mf.cur == p0+1) {
		// An internal invariant, not an input condition: the match finder
		// and the encoder must never disagree about the position.
		panic("pbzx: match finder out of step with the encoder")
	}
	var ms []match
	if e.cached {
		e.cached = false
		ms = e.matches
	} else {
		e.matches = e.mf.find(e.matches[:0])
		ms = e.matches
	}

	// A repeat or match of niceLen or more is taken at once, without a
	// search: nothing shorter is likely to beat it, and searching long runs
	// would be slow. Repeats are preferred, being cheaper to code.
	avail := min(e.n-p0, maxMatch)
	if avail >= 2 {
		bestRep, bestLen := 0, 0
		for i, d := range e.reps {
			src := p0 - int(d) - 1
			if src < 0 {
				continue
			}
			if l := commonLen(e.data, src, p0, avail); l > bestLen {
				bestRep, bestLen = i, l
			}
		}
		if bestLen >= niceLen {
			e.path = append(e.path, symbol{kindRep, uint32(bestLen), uint32(bestRep)})
			e.skipMatchFinder(bestLen - 1)
			return
		}
		if k := len(ms); k > 0 && int(ms[k-1].len) >= niceLen {
			l := ms[k-1]
			e.path = append(e.path, symbol{kindMatch, l.len, l.dist})
			e.skipMatchFinder(int(l.len) - 1)
			return
		}
	}

	// The search. lenEnd is the furthest node reached so far; nodes past
	// it are uninitialised.
	opts := e.opts
	opts[0] = node{state: uint8(e.state), reps: e.reps}
	lenEnd, cur := 0, 0
	for {
		lenEnd = e.expand(cur, ms, lenEnd)
		cur++
		if cur >= lenEnd {
			break
		}
		e.matches = e.mf.find(e.matches[:0])
		ms = e.matches
		if k := len(ms); k > 0 && int(ms[k-1].len) >= niceLen {
			// Stop here. The next parse starts at this position and takes
			// the long match from the cache.
			e.cached = true
			lenEnd = cur
			break
		}
	}

	// Read the path back from lenEnd to the start, then reverse it.
	for j := lenEnd; j > 0; {
		nd := &opts[j]
		e.path = append(e.path, symbol{nd.kind, uint32(j - int(nd.prev)), nd.dist})
		j = int(nd.prev)
	}
	for i, j := 0, len(e.path)-1; i < j; i, j = i+1, j-1 {
		e.path[i], e.path[j] = e.path[j], e.path[i]
	}
}

// grow marks the nodes after lenEnd, up to end, as unreached, and returns
// end as the new lenEnd.
func grow(opts []node, lenEnd, end int) int {
	for j := lenEnd + 1; j <= end; j++ {
		opts[j].price = infPrice
	}
	return end
}

// expand tries every symbol that can start at node cur, given the matches
// ms found at its position: a literal, a short rep, each repeat distance at
// every length it matches, and each new match at every length up to its
// own. Any node reached more cheaply than before takes the new path. It
// returns the furthest node reached so far.
//
// Lengths are tried from minMatch up because a shorter match can be the
// better start: the bytes after it might continue more cheaply.
func (e *encoder) expand(cur int, ms []match, lenEnd int) int {
	opts := e.opts
	nd := &opts[cur]
	p := e.pos + cur
	posState := uint32(p & posStateMask)
	st := uint32(nd.state)
	reps := nd.reps
	price := nd.price
	m := &e.m
	data := e.data

	if lenEnd < cur+1 {
		lenEnd = grow(opts, lenEnd, cur+1)
	}
	// Symbols may not run past the input, the longest LZMA length, or the
	// node array.
	avail := min(e.n-p, maxMatch, optsSize-1-cur)
	curByte := uint32(data[p])
	isM := m.isMatch[st<<4|posState]
	src0 := p - int(reps[0]) - 1
	next := &opts[cur+1]

	// A literal, coded against the last match's byte after a match.
	var lit uint32
	if st < 7 {
		lit = literalPrice(e.literalProbs(p), curByte)
	} else {
		lit = literalPriceMatched(e.literalProbs(p), curByte, uint32(data[src0]))
	}
	if c := price + price0(isM) + lit; c < next.price {
		*next = node{price: c, prev: int32(cur), kind: kindLit, state: uint8(litNext(st)), reps: reps}
	}
	// A short rep: one byte from the most recent distance.
	if src0 >= 0 && uint32(data[src0]) == curByte {
		c := price + price1(isM) + price1(m.isRep[st]) + price0(m.isRepG0[st]) + price0(m.isRep0Long[st<<4|posState])
		if c < next.price {
			*next = node{price: c, prev: int32(cur), kind: kindShortRep, state: uint8(shortRepNext(st)), reps: reps}
		}
	}
	if avail < 2 {
		return lenEnd
	}

	// Repeats, at every length each distance matches. The distance used
	// moves to the front of the repeat list.
	repBase := price + price1(isM) + price1(m.isRep[st])
	repLens := &e.repLenP.price[posState]
	repState := uint8(repNext(st))
	for i := 0; i < 4; i++ {
		src := p - int(reps[i]) - 1
		if src < 0 {
			continue
		}
		l := commonLen(data, src, p, avail)
		if l < minMatch {
			continue
		}
		if cur+l > lenEnd {
			lenEnd = grow(opts, lenEnd, cur+l)
		}
		base := repBase + e.repIdxPrice(i, st, posState)
		nr := reps
		d := nr[i]
		for j := i; j > 0; j-- {
			nr[j] = nr[j-1]
		}
		nr[0] = d
		for ln := minMatch; ln <= l; ln++ {
			t := &opts[cur+ln]
			if c := base + repLens[ln-minMatch]; c < t.price {
				*t = node{price: c, prev: int32(cur), dist: uint32(i), kind: kindRep, state: repState, reps: nr}
			}
		}
	}

	// New matches. ms is in increasing length, and each match covers the
	// lengths above the previous one: those are the closest distances
	// found for those lengths.
	if len(ms) > 0 {
		base := price + price1(isM) + price0(m.isRep[st])
		lens := &e.lenP.price[posState]
		matchState := uint8(matchNext(st))
		start := minMatch
		for _, mt := range ms {
			end := min(int(mt.len), avail)
			if end < start {
				continue
			}
			if cur+end > lenEnd {
				lenEnd = grow(opts, lenEnd, cur+end)
			}
			nr := [4]uint32{mt.dist, reps[0], reps[1], reps[2]}
			for ln := start; ln <= end; ln++ {
				t := &opts[cur+ln]
				c := base + lens[ln-minMatch] + e.distPriceOf(mt.dist, lenState(ln))
				if c < t.price {
					*t = node{price: c, prev: int32(cur), dist: mt.dist, kind: kindMatch, state: matchState, reps: nr}
				}
			}
			start = end + 1
		}
	}
	return lenEnd
}
