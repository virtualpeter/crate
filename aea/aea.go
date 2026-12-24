// Package aea reads Apple Encrypted Archive (.aea) files that use
// profile 0, the signed unencrypted profile Xcode 27.3 ships in.
package aea

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/virtualpeter/pbzx"
)

const (
	magicAEA     = "AEA1"
	profile0     = 0
	sigSize      = 128
	encSize      = 32
	saltSize     = 32
	hmacSize     = 32
	rootHdrSize  = 48
	prologueTail = sigSize + encSize + saltSize + hmacSize + rootHdrSize + hmacSize
	cacheLimit   = 4
	xzMagic      = "\xfd7zXZ\x00"
)

// IsAEA reports whether path looks like an Apple .aea archive.
func IsAEA(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".aea")
}

// Info is one indexed member of an Apple Archive payload.
type Info struct {
	Name    string
	Mode    os.FileMode
	Size    int64
	ModTime time.Time
	Nlink   uint32
	LinkID  uint64
	UID     uint32
	GID     uint32
}

// Archive is an opened profile-0 AEA. Open verifies signatures, HMACs and
// segment checksums, then indexes the inner Apple Archive. Sparse reads
// decode xz segments on demand; Spill writes the decoded payload to a temp
// file so later reads can seek.
type Archive struct {
	path        string
	file        *os.File
	rawSize     int64
	segSize     uint32
	compression byte
	checksum    byte
	segs        []segment
	entries     map[string]*entry
	kids        map[string][]string
	cache       map[int][]byte
	order       []int
	payload     *os.File
	payloadPath string
	fallback    time.Time
	mu          sync.Mutex
}

type segment struct {
	offset       int64
	uncompressed uint32
	compressed   uint32
	checksum     [32]byte
	hmac         [32]byte
	cluster      uint32
	index        uint32
}

type entry struct {
	info    Info
	unix    uint32
	target  string
	dataOff int64
	xattrs  map[string][]byte
}

type rootHeader struct {
	rawSize            uint64
	containerSize      uint64
	segmentSize        uint32
	segmentsPerCluster uint32
	compression        byte
	checksum           byte
}

// Open verifies name and indexes its Apple Archive payload without writing
// it to disk.
func Open(name string) (*Archive, error) {
	return open(name, false)
}

// OpenSpill indexes name and writes the decoded payload to a temp file
// during that same pass. Close removes the temp file.
func OpenSpill(name string) (*Archive, error) {
	return open(name, true)
}

func open(name string, spill bool) (*Archive, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	a := &Archive{
		path: name, file: f,
		entries: map[string]*entry{}, kids: map[string][]string{},
		cache: map[int][]byte{}, fallback: st.ModTime(),
	}
	if err := a.load(st.Size(), spill); err != nil {
		_ = a.Close()
		return nil, err
	}
	return a, nil
}

// Close releases the archive and removes any spilled payload file.
func (a *Archive) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	if a.payload != nil {
		err = a.payload.Close()
		if rmErr := os.Remove(a.payloadPath); err == nil {
			err = rmErr
		}
		a.payload, a.payloadPath = nil, ""
	}
	if a.file != nil {
		err = errors.Join(err, a.file.Close())
		a.file = nil
	}
	a.cache, a.order = nil, nil
	return err
}

// Spill writes the decoded Apple Archive payload to a temp file if it is
// not already there. Later ReadFile calls seek that file instead of
// decoding xz segments.
func (a *Archive) Spill() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.spillLocked()
}

func (a *Archive) spillLocked() error {
	if a.payload != nil {
		return nil
	}
	if a.file == nil {
		return fmt.Errorf("%s: archive is closed", a.path)
	}
	f, err := os.CreateTemp("", "crate-aea-*")
	if err != nil {
		return err
	}
	var written int64
	for i, seg := range a.segs {
		plain, err := a.decodeStored(i, seg)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return err
		}
		n, err := f.Write(plain)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return err
		}
		written += int64(n)
	}
	if written != a.rawSize {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return fmt.Errorf("%s: spilled %d bytes, indexed %d", a.path, written, a.rawSize)
	}
	a.payload, a.payloadPath = f, f.Name()
	a.cache, a.order = nil, nil
	return nil
}

func (a *Archive) decodeStored(i int, seg segment) ([]byte, error) {
	stored := make([]byte, seg.compressed)
	if _, err := a.file.ReadAt(stored, seg.offset); err != nil {
		return nil, err
	}
	plain, err := expandSegment(stored, seg, a.compression, a.checksum)
	if err != nil {
		return nil, fmt.Errorf("%s: segment %d: %w", a.path, i, err)
	}
	return plain, nil
}

func (a *Archive) load(fileSize int64, spill bool) error {
	pro, err := readPrologue(a.file)
	if err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	if pro.profile != profile0 {
		return fmt.Errorf("%s: unsupported AEA profile %d", a.path, pro.profile)
	}
	cert, pub, err := parseCertChain(pro.auth)
	if err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	if err := verifyPrologueSignature(pro.raw, pro.sigOff, cert); err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	if uint64(fileSize) != binary.LittleEndian.Uint64(pro.root[8:]) {
		return fmt.Errorf("%s: container size %d, file is %d", a.path, binary.LittleEndian.Uint64(pro.root[8:]), fileSize)
	}
	amk, err := profile0MainKey(pro.enc, pro.salt, pub)
	if err != nil {
		return err
	}
	rhek, err := rootHeaderKey(amk)
	if err != nil {
		return err
	}
	ad := append(append([]byte(nil), pro.clusterHMAC...), pro.auth...)
	if !hmacEqual(rhek, pro.root, ad, pro.rootHMAC) {
		return fmt.Errorf("%s: root header HMAC mismatch", a.path)
	}
	root, err := parseRoot(pro.root)
	if err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	if root.containerSize != uint64(fileSize) {
		return fmt.Errorf("%s: container size %d, file is %d", a.path, root.containerSize, fileSize)
	}
	if root.compression != 'x' && root.compression != '-' {
		return fmt.Errorf("%s: unsupported compression %q", a.path, root.compression)
	}
	if root.checksum != 2 && root.checksum != 0 {
		return fmt.Errorf("%s: unsupported checksum %d", a.path, root.checksum)
	}
	if root.segmentSize == 0 || root.segmentsPerCluster == 0 {
		return fmt.Errorf("%s: invalid segment layout", a.path)
	}
	a.rawSize = int64(root.rawSize)
	a.segSize = root.segmentSize
	a.compression = root.compression
	a.checksum = root.checksum

	off := int64(len(pro.raw))
	var (
		remain     = root.rawSize
		clusterIdx uint32
		expectHMAC = pro.clusterHMAC
		lastNext   []byte
	)
	a.entries["/"] = &entry{info: Info{Name: "/", Mode: os.ModeDir | 0755, ModTime: a.fallback, Nlink: 1}}
	hard := map[uint64]*entry{}
	var (
		decoded int64
		pending []byte
		spilled int64
	)
	if spill {
		f, err := os.CreateTemp("", "crate-aea-*")
		if err != nil {
			return err
		}
		a.payload, a.payloadPath = f, f.Name()
	}
	for remain > 0 {
		segs, next, consumed, err := a.readCluster(off, clusterIdx, root, amk, expectHMAC, remain)
		if err != nil {
			return fmt.Errorf("%s: %w", a.path, err)
		}
		for _, seg := range segs {
			plain, err := a.decodeSegment(seg, root.compression, amk)
			if err != nil {
				return fmt.Errorf("%s: segment %d: %w", a.path, len(a.segs), err)
			}
			if a.payload != nil {
				n, err := a.payload.Write(plain)
				if err != nil {
					return err
				}
				spilled += int64(n)
			}
			pending = append(pending, plain...)
			n, err := a.consumeEntries(&pending, decoded, hard)
			if err != nil {
				return fmt.Errorf("%s: %w", a.path, err)
			}
			decoded += int64(n)
			a.segs = append(a.segs, seg)
			remain -= uint64(seg.uncompressed)
		}
		off += consumed
		lastNext = next
		expectHMAC = next
		clusterIdx++
		if clusterIdx > 1<<20 {
			return fmt.Errorf("%s: too many clusters", a.path)
		}
	}
	if decoded+int64(len(pending)) != a.rawSize {
		return fmt.Errorf("%s: decoded %d bytes, header says %d", a.path, decoded+int64(len(pending)), a.rawSize)
	}
	if a.payload != nil && spilled != a.rawSize {
		return fmt.Errorf("%s: spilled %d bytes, indexed %d", a.path, spilled, a.rawSize)
	}
	if len(pending) > 0 {
		return fmt.Errorf("%s: truncated Apple Archive entry", a.path)
	}
	if off < fileSize {
		pad := make([]byte, fileSize-off)
		if _, err := a.file.ReadAt(pad, off); err != nil {
			return err
		}
		pak, err := paddingKey(amk)
		if err != nil {
			return err
		}
		mac := hmac.New(sha256.New, pak)
		mac.Write(pad)
		if !hmac.Equal(mac.Sum(nil), lastNext) {
			return fmt.Errorf("%s: padding HMAC mismatch", a.path)
		}
	} else if off > fileSize {
		return fmt.Errorf("%s: archive truncated", a.path)
	}
	a.finishHardlinks(hard)
	for parent := range a.kids {
		sort.Strings(a.kids[parent])
	}
	return nil
}

type prologue struct {
	raw         []byte
	profile     uint32
	auth        []byte
	sigOff      int
	enc         []byte
	salt        []byte
	rootHMAC    []byte
	root        []byte
	clusterHMAC []byte
}

func readPrologue(r io.ReaderAt) (*prologue, error) {
	var hdr [12]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return nil, err
	}
	if string(hdr[:4]) != magicAEA {
		return nil, errors.New("not an AEA archive")
	}
	profile := binary.LittleEndian.Uint32(hdr[4:])
	authLen := binary.LittleEndian.Uint32(hdr[8:])
	if authLen > 16<<20 {
		return nil, errors.New("auth data is too large")
	}
	total := 12 + int(authLen) + prologueTail
	raw := make([]byte, total)
	if _, err := r.ReadAt(raw, 0); err != nil {
		return nil, err
	}
	p := &prologue{raw: raw, profile: profile & 0xffffff, auth: raw[12 : 12+authLen]}
	off := 12 + int(authLen)
	p.sigOff = off
	off += sigSize
	p.enc = raw[off : off+encSize]
	off += encSize
	p.salt = raw[off : off+saltSize]
	off += saltSize
	p.rootHMAC = raw[off : off+hmacSize]
	off += hmacSize
	p.root = raw[off : off+rootHdrSize]
	off += rootHdrSize
	p.clusterHMAC = raw[off : off+hmacSize]
	return p, nil
}

func parseRoot(b []byte) (rootHeader, error) {
	if len(b) != rootHdrSize {
		return rootHeader{}, errors.New("bad root header")
	}
	h := rootHeader{
		rawSize:            binary.LittleEndian.Uint64(b[0:]),
		containerSize:      binary.LittleEndian.Uint64(b[8:]),
		segmentSize:        binary.LittleEndian.Uint32(b[16:]),
		segmentsPerCluster: binary.LittleEndian.Uint32(b[20:]),
		compression:        b[24],
		checksum:           b[25],
	}
	return h, nil
}

func checksumLen(alg byte) int {
	if alg == 2 {
		return 32
	}
	return 0
}

func (a *Archive) readCluster(off int64, index uint32, root rootHeader, amk, expect []byte, remain uint64) ([]segment, []byte, int64, error) {
	sumLen := checksumLen(root.checksum)
	infoSize := int(root.segmentsPerCluster) * (8 + sumLen)
	hmacBlock := hmacSize + int(root.segmentsPerCluster)*hmacSize
	hdr := make([]byte, infoSize+hmacBlock)
	if _, err := a.file.ReadAt(hdr, off); err != nil {
		return nil, nil, 0, err
	}
	info := hdr[:infoSize]
	next := hdr[infoSize : infoSize+hmacSize]
	segHMACs := hdr[infoSize+hmacSize:]
	ck, err := clusterKey(amk, index)
	if err != nil {
		return nil, nil, 0, err
	}
	chek, err := clusterHeaderKey(ck)
	if err != nil {
		return nil, nil, 0, err
	}
	ad := append(append([]byte(nil), next...), segHMACs...)
	if !hmacEqual(chek, info, ad, expect) {
		return nil, nil, 0, fmt.Errorf("cluster %d HMAC mismatch", index)
	}
	dataOff := off + int64(len(hdr))
	var segs []segment
	consumed := int64(len(hdr))
	for i := 0; i < int(root.segmentsPerCluster); i++ {
		rec := info[i*(8+sumLen):]
		uncompressed := binary.LittleEndian.Uint32(rec[0:])
		compressed := binary.LittleEndian.Uint32(rec[4:])
		if uncompressed == 0 && compressed == 0 {
			break
		}
		if uncompressed == 0 || uncompressed > root.segmentSize {
			return nil, nil, 0, fmt.Errorf("cluster %d: bad segment size", index)
		}
		if uint64(uncompressed) > remain {
			return nil, nil, 0, fmt.Errorf("cluster %d: segment exceeds raw size", index)
		}
		seg := segment{
			offset: dataOff, uncompressed: uncompressed, compressed: compressed,
			cluster: index, index: uint32(i),
		}
		if sumLen == 32 {
			copy(seg.checksum[:], rec[8:40])
		}
		copy(seg.hmac[:], segHMACs[i*hmacSize:(i+1)*hmacSize])
		segs = append(segs, seg)
		dataOff += int64(compressed)
		consumed += int64(compressed)
		remain -= uint64(uncompressed)
		if remain == 0 {
			break
		}
	}
	if len(segs) == 0 {
		return nil, nil, 0, fmt.Errorf("cluster %d: empty", index)
	}
	return segs, append([]byte(nil), next...), consumed, nil
}

func (a *Archive) decodeSegment(seg segment, compression byte, amk []byte) ([]byte, error) {
	stored := make([]byte, seg.compressed)
	if _, err := a.file.ReadAt(stored, seg.offset); err != nil {
		return nil, err
	}
	ck, err := clusterKey(amk, seg.cluster)
	if err != nil {
		return nil, err
	}
	sk, err := segmentKey(ck, seg.index)
	if err != nil {
		return nil, err
	}
	if !hmacEqual(sk, stored, nil, seg.hmac[:]) {
		return nil, errors.New("HMAC mismatch")
	}
	return expandSegment(stored, seg, compression, a.checksum)
}

func expandSegment(stored []byte, seg segment, compression, checksum byte) ([]byte, error) {
	var plain []byte
	switch {
	case compression == '-' || (len(stored) == int(seg.uncompressed) && !bytes.HasPrefix(stored, []byte(xzMagic))):
		plain = stored
	case compression == 'x':
		out, err := pbzx.DecodeXZ(stored)
		if err != nil {
			return nil, err
		}
		plain = out
	default:
		return nil, fmt.Errorf("unsupported compression %q", compression)
	}
	if len(plain) != int(seg.uncompressed) {
		return nil, fmt.Errorf("decoded %d bytes, want %d", len(plain), seg.uncompressed)
	}
	if checksum == 2 {
		sum := sha256.Sum256(plain)
		if !hmac.Equal(sum[:], seg.checksum[:]) {
			return nil, errors.New("checksum mismatch")
		}
	}
	return plain, nil
}

func (a *Archive) consumeEntries(pending *[]byte, decoded int64, hard map[uint64]*entry) (int, error) {
	buf := *pending
	off := 0
	for off < len(buf) {
		item, n, err := parseAAEntry(buf[off:])
		if err == errNeedMore {
			break
		}
		if err != nil {
			return 0, err
		}
		if err := a.addEntry(item, decoded+int64(off), hard); err != nil {
			return 0, err
		}
		off += n
	}
	*pending = buf[off:]
	return off, nil
}

func (a *Archive) addEntry(item aaEntry, entryOff int64, hard map[uint64]*entry) error {
	name, err := cleanAAPath(item.path)
	if err != nil {
		return err
	}
	if name == "/" {
		return nil
	}
	if err := a.ensureParents(name); err != nil {
		return err
	}
	e := &entry{
		unix: item.unixMode(), dataOff: item.dataOff + entryOff,
		target: item.link, xattrs: item.xattrs,
		info: Info{
			Name: path.Base(name), Mode: modeFromUnix(item.unixMode()),
			Size: item.size, ModTime: item.modTime(a.fallback),
			Nlink: 1, LinkID: item.hlc, UID: item.uid, GID: item.gid,
		},
	}
	if item.hlc != 0 {
		if first, ok := hard[item.hlc]; ok {
			e.dataOff = first.dataOff
			e.info.Size = first.info.Size
			first.info.Nlink++
			e.info.Nlink = first.info.Nlink
		} else {
			hard[item.hlc] = e
		}
	}
	if item.kind == 'L' {
		e.info.Size = int64(len(item.link))
		e.info.Mode |= os.ModeSymlink
	}
	if item.kind == 'D' {
		e.info.Size = 0
		e.info.Mode |= os.ModeDir
	}
	if e.info.LinkID == 0 {
		e.info.LinkID = 1<<32 | uint64(len(a.entries)+1)
	}
	if _, ok := a.entries[name]; ok {
		return fmt.Errorf("duplicate path %s", name)
	}
	a.entries[name] = e
	parent := path.Dir(name)
	a.kids[parent] = append(a.kids[parent], name)
	return nil
}

func (a *Archive) finishHardlinks(hard map[uint64]*entry) {
	for _, first := range hard {
		for _, other := range a.entries {
			if other.info.LinkID == first.info.LinkID {
				other.info.Nlink = first.info.Nlink
			}
		}
	}
}

func (a *Archive) ensureParents(name string) error {
	for parent := path.Dir(name); parent != "/"; parent = path.Dir(parent) {
		if _, ok := a.entries[parent]; ok {
			continue
		}
		a.entries[parent] = &entry{info: Info{
			Name: path.Base(parent), Mode: os.ModeDir | 0755, ModTime: a.fallback, Nlink: 1,
		}}
		a.kids[path.Dir(parent)] = append(a.kids[path.Dir(parent)], parent)
	}
	return nil
}

func cleanAAPath(p string) (string, error) {
	p = strings.TrimPrefix(p, "./")
	if p == "." || p == "" {
		return "/", nil
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") || p == ".." {
		return "", fmt.Errorf("unsafe path %q", p)
	}
	return "/" + path.Clean(p), nil
}

func modeFromUnix(unix uint32) os.FileMode {
	mode := os.FileMode(unix & 0777)
	switch unix & syscall.S_IFMT {
	case syscall.S_IFDIR:
		mode |= os.ModeDir
	case syscall.S_IFLNK:
		mode |= os.ModeSymlink
	}
	if unix&04000 != 0 {
		mode |= os.ModeSetuid
	}
	if unix&02000 != 0 {
		mode |= os.ModeSetgid
	}
	if unix&01000 != 0 {
		mode |= os.ModeSticky
	}
	return mode
}

func cleanPath(p string) string {
	p = path.Clean("/" + strings.TrimPrefix(p, "/"))
	if p == "." {
		return "/"
	}
	return p
}

// Lstat returns metadata for path inside the archive.
func (a *Archive) Lstat(p string) (Info, error) {
	e, ok := a.entries[cleanPath(p)]
	if !ok {
		return Info{}, fmt.Errorf("%s: %s not found", a.path, p)
	}
	return e.info, nil
}

// ReadDir lists a directory.
func (a *Archive) ReadDir(p string) ([]Info, error) {
	p = cleanPath(p)
	e, ok := a.entries[p]
	if !ok {
		return nil, fmt.Errorf("%s: %s not found", a.path, p)
	}
	if !e.info.Mode.IsDir() {
		return nil, fmt.Errorf("%s: %s is not a directory", a.path, p)
	}
	var out []Info
	for _, child := range a.kids[p] {
		out = append(out, a.entries[child].info)
	}
	return out, nil
}

// Apps returns top-level .app bundles.
func (a *Archive) Apps() ([]string, error) {
	var apps []string
	for _, child := range a.kids["/"] {
		e := a.entries[child]
		if e.info.Mode.IsDir() && strings.HasSuffix(e.info.Name, ".app") {
			apps = append(apps, child)
		}
	}
	return apps, nil
}

// Readlink returns a symlink target.
func (a *Archive) Readlink(p string) (string, error) {
	e, ok := a.entries[cleanPath(p)]
	if !ok {
		return "", fmt.Errorf("%s: %s not found", a.path, p)
	}
	if e.info.Mode&os.ModeSymlink == 0 {
		return "", fmt.Errorf("%s: %s is not a symlink", a.path, p)
	}
	return e.target, nil
}

// ReadFile returns a regular file's contents.
func (a *Archive) ReadFile(p string) ([]byte, error) {
	e, ok := a.entries[cleanPath(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %s not found", a.path, p)
	}
	if !e.info.Mode.IsRegular() {
		return nil, fmt.Errorf("%s: %s is not a regular file", a.path, p)
	}
	return a.readAt(e.dataOff, e.info.Size)
}

// Xattrs returns Apple Archive extended attributes for path.
func (a *Archive) Xattrs(p string) (map[string][]byte, error) {
	e, ok := a.entries[cleanPath(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %s not found", a.path, p)
	}
	if len(e.xattrs) == 0 {
		return nil, nil
	}
	out := make(map[string][]byte, len(e.xattrs))
	for k, v := range e.xattrs {
		out[k] = append([]byte(nil), v...)
	}
	return out, nil
}

func (a *Archive) readAt(off, n int64) ([]byte, error) {
	if n == 0 {
		return []byte{}, nil
	}
	if off < 0 || n < 0 || off+n > a.rawSize {
		return nil, fmt.Errorf("%s: read past end of payload", a.path)
	}
	a.mu.Lock()
	payload := a.payload
	a.mu.Unlock()
	if payload != nil {
		out := make([]byte, n)
		if _, err := payload.ReadAt(out, off); err != nil {
			return nil, err
		}
		return out, nil
	}
	out := make([]byte, 0, n)
	for n > 0 {
		i := int(off / int64(a.segSize))
		seg, err := a.segment(i)
		if err != nil {
			return nil, err
		}
		start := off - int64(i)*int64(a.segSize)
		take := int64(len(seg)) - start
		if take > n {
			take = n
		}
		if take <= 0 {
			return nil, fmt.Errorf("%s: short segment %d", a.path, i)
		}
		out = append(out, seg[start:start+take]...)
		off += take
		n -= take
	}
	return out, nil
}

func (a *Archive) segment(i int) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file == nil {
		return nil, fmt.Errorf("%s: archive is closed", a.path)
	}
	if data, ok := a.cache[i]; ok {
		return data, nil
	}
	if i < 0 || i >= len(a.segs) {
		return nil, fmt.Errorf("%s: segment %d out of range", a.path, i)
	}
	// HMAC and checksums were verified at Open. Decode again for reads.
	plain, err := a.decodeStored(i, a.segs[i])
	if err != nil {
		return nil, err
	}
	a.cache[i] = plain
	a.order = append(a.order, i)
	for len(a.order) > cacheLimit {
		old := a.order[0]
		a.order = a.order[1:]
		delete(a.cache, old)
	}
	return plain, nil
}

// Verify checks that every member can be read.
func (a *Archive) Verify() error {
	if err := a.Spill(); err != nil {
		return err
	}
	for name, e := range a.entries {
		switch {
		case e.info.Mode.IsDir():
			if _, err := a.ReadDir(name); err != nil {
				return err
			}
		case e.info.Mode&os.ModeSymlink != 0:
			if _, err := a.Readlink(name); err != nil {
				return err
			}
		case e.info.Mode.IsRegular():
			data, err := a.ReadFile(name)
			if err != nil {
				return err
			}
			if int64(len(data)) != e.info.Size {
				return fmt.Errorf("%s: %s: read %d bytes, want %d", a.path, name, len(data), e.info.Size)
			}
		}
	}
	return nil
}

// Extract writes path to dest.
func (a *Archive) Extract(src, dest string) error {
	if err := a.Spill(); err != nil {
		return err
	}
	src = cleanPath(src)
	e, ok := a.entries[src]
	if !ok {
		return fmt.Errorf("%s: %s not found", a.path, src)
	}
	return a.extract(src, dest, e, map[uint64]string{})
}

func (a *Archive) extract(src, dest string, e *entry, linked map[uint64]string) error {
	switch {
	case e.info.Mode.IsDir():
		if err := os.MkdirAll(dest, e.info.Mode.Perm()); err != nil {
			return err
		}
		for _, child := range a.kids[src] {
			if err := a.extract(child, filepath.Join(dest, a.entries[child].info.Name), a.entries[child], linked); err != nil {
				return err
			}
		}
		return os.Chmod(dest, e.info.Mode.Perm())
	case e.info.Mode&os.ModeSymlink != 0:
		_ = os.Remove(dest)
		return os.Symlink(e.target, dest)
	case e.info.Mode.IsRegular():
		if e.info.Nlink > 1 {
			if prev, ok := linked[e.info.LinkID]; ok {
				_ = os.Remove(dest)
				return os.Link(prev, dest)
			}
		}
		data, err := a.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, e.info.Mode.Perm()); err != nil {
			return err
		}
		if e.info.Nlink > 1 {
			linked[e.info.LinkID] = dest
		}
		return os.Chmod(dest, e.info.Mode.Perm()|e.info.Mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky))
	default:
		return fmt.Errorf("%s: unsupported file type", src)
	}
}
