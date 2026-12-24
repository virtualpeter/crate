package pkg

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/virtualpeter/c1p0"
	"github.com/virtualpeter/gobom"
	"github.com/virtualpeter/pbzx"
)

// node is one payload entry. Only metadata is held in memory; file contents
// are streamed from source when the payload is written.
type node struct {
	name      string      // "." or "./a/b"
	source    string      // host path; empty for a synthetic directory
	mode      os.FileMode // Go mode, for materialising the tree
	unix      uint32      // st_mode including the file type bits
	mtime     time.Time
	size      int64 // lstat size
	target    string
	dev, ino  uint64
	nlink     uint32
	group     int // 1-based hard-link group of a regular file, or 0
	children  int
	sidecar   bool
	data      []byte // AppleDouble bytes for a sidecar
	owner     uint32 // owner's unix mode, for the BOM sidecar record
	uid, gid  uint32
	src       int // source index, or -1 for a generated directory
	xattrs    map[string][]byte
	xattrsSet bool
	image     string // DMG path when the node comes from a disk image
	inner     string // path inside the image volume
}

// manifest describes the payload tree in archive order: a directory
// precedes its contents and siblings are sorted by name.
type manifest struct {
	nodes     []node
	component bool           // the root is synthetic and excluded from the counters
	assembled bool           // mixed or dest==src payload installed at /
	dirs      map[string]int // directory name to node index
	firsts    map[int]int    // hard-link group to the index of its first name
	sums      []uint32       // POSIX cksum of each regular file's first name
	summed    []bool
	dmgs      *dmgCache
	xips      *xipCache
	aeas      *aeaCache
	sess      *ArchiveSession
}

func (m *manifest) zeroRoot() bool {
	return m.component
}

type inode struct{ dev, ino uint64 }

func (m *manifest) add(n node) {
	if m.dirs == nil {
		m.dirs, m.firsts = make(map[string]int), make(map[int]int)
	}
	if len(m.nodes) > 0 {
		m.nodes[m.dirs[n.name[:strings.LastIndexByte(n.name, '/')]]].children++
	}
	if n.mode.IsDir() {
		m.dirs[n.name] = len(m.nodes)
	}
	if _, ok := m.firsts[n.group]; !ok && n.group != 0 {
		m.firsts[n.group] = len(m.nodes)
	}
	m.nodes = append(m.nodes, n)
}

func statNode(name, source string, info os.FileInfo) (node, error) {
	stat := info.Sys().(*syscall.Stat_t)
	n := node{
		name: name, source: source, mode: info.Mode(), unix: uint32(stat.Mode), mtime: info.ModTime(),
		size: info.Size(), dev: uint64(stat.Dev), ino: uint64(stat.Ino), nlink: uint32(stat.Nlink),
	}
	switch {
	case info.IsDir(), info.Mode().IsRegular():
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err != nil {
			return n, err
		}
		n.target = target
	default:
		return n, fmt.Errorf("%s: unsupported file type %s", source, info.Mode().Type())
	}
	return n, nil
}

// walk adds src and everything below it as prefix. WalkDir visits names in
// lexical order and reports each entry's lstat information once.
func (m *manifest) walk(src, prefix string, filter bool) error {
	if resolved, err := resolveAppSourceIfAppSession(src, m.sess); err != nil {
		return err
	} else {
		src = resolved
	}
	if image, inner, ok := SplitXIP(src); ok {
		return m.walkXIP(image, inner, prefix, filter)
	}
	if image, inner, ok := SplitAEA(src); ok {
		return m.walkAEA(image, inner, prefix, filter)
	}
	if image, inner, ok := SplitDMG(src); ok {
		return m.walkDMG(image, inner, prefix, filter)
	}
	groups := make(map[inode]int)
	for _, n := range m.nodes {
		if n.group != 0 {
			groups[inode{n.dev, n.ino}] = n.group
		}
	}
	before := len(m.nodes)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filter && path != src && excluded(d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if path == src && !info.IsDir() {
			return fmt.Errorf("%s: expected a directory", src)
		}
		name := prefix
		if path != src {
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			name += "/" + filepath.ToSlash(rel)
		}
		n, err := statNode(name, path, info)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink > 1 {
			key := inode{n.dev, n.ino}
			if groups[key] == 0 {
				groups[key] = len(groups) + 1
			}
			n.group = groups[key]
		}
		m.add(n)
		return nil
	})
	if err != nil {
		return err
	}
	Tracef("walk %s entries=%d", src, len(m.nodes)-before)
	return nil
}

// scanDirectory describes a directory installed in place, like pkgbuild
// --root. With filter, pkgbuild's default exclusions are skipped.
func scanDirectory(src string, filter bool) (*manifest, error) {
	return scanDirectorySession(src, filter, nil)
}

func scanDirectorySession(src string, filter bool, sess *ArchiveSession) (*manifest, error) {
	if sess == nil {
		sess = NewArchiveSession()
	}
	m := &manifest{dmgs: sess.dmgs, xips: sess.xips, aeas: sess.aeas, sess: sess}
	clean := src
	if _, _, ok := SplitArchive(src); !ok {
		clean = filepath.Clean(src)
	}
	if err := m.walk(clean, ".", filter); err != nil {
		return nil, err
	}
	return m.finish(), nil
}

// scanBundle describes a bundle installed by name, like pkgbuild
// --component. The synthetic root takes the parent directory's mode and
// time. Bundles are not filtered.
func scanBundle(bundle string) (*manifest, error) {
	return scanBundleSession(bundle, nil)
}

func scanBundleSession(bundle string, sess *ArchiveSession) (*manifest, error) {
	if sess == nil {
		sess = NewArchiveSession()
	}
	resolved, err := resolveAppSourceSession(bundle, sess)
	if err != nil {
		return nil, err
	}
	bundle = resolved
	m := &manifest{component: true, dmgs: sess.dmgs, xips: sess.xips, aeas: sess.aeas, sess: sess}
	if image, _, ok := SplitArchive(bundle); ok {
		st, err := os.Stat(image)
		if err != nil {
			return nil, err
		}
		m.add(syntheticDir(".", os.ModeDir|0755, syscall.S_IFDIR|0755, st.ModTime()))
		if err := m.walk(bundle, "./"+dmgBase(bundle), false); err != nil {
			return nil, err
		}
		return m.finish(), nil
	}
	bundle = filepath.Clean(bundle)
	parent, err := os.Stat(filepath.Dir(bundle))
	if err != nil {
		return nil, err
	}
	m.add(syntheticDir(".", parent.Mode(), uint32(parent.Sys().(*syscall.Stat_t).Mode), parent.ModTime()))
	if err := m.walk(bundle, "./"+filepath.Base(bundle), false); err != nil {
		return nil, err
	}
	return m.finish(), nil
}

// scanBinary describes one regular file at a relative path, below
// synthetic 0755 directories.
func scanBinary(binary, rel string) (*manifest, error) {
	if rel == "" {
		rel = filepath.Base(binary)
	}
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("invalid relative binary path %q", rel)
	}
	info, err := os.Lstat(binary)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected a regular file", binary)
	}
	m := &manifest{}
	now := time.Now()
	m.add(syntheticDir(".", os.ModeDir|0755, syscall.S_IFDIR|0755, now))
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	name := "."
	for _, dir := range parts[:len(parts)-1] {
		name += "/" + dir
		m.add(syntheticDir(name, os.ModeDir|0755, syscall.S_IFDIR|0755, now))
	}
	n, err := statNode(name+"/"+parts[len(parts)-1], binary, info)
	if err != nil {
		return nil, err
	}
	m.add(n)
	return m.finish(), nil
}

// scanFile describes one regular file or symlink at a relative path, below
// synthetic 0755 directories.
func scanFile(src, rel string) (*manifest, error) {
	if rel == "" {
		rel = filepath.Base(src)
	}
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("invalid relative file path %q", rel)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s: expected a regular file or symlink", src)
	}
	m := &manifest{}
	now := time.Now()
	m.add(syntheticDir(".", os.ModeDir|0755, syscall.S_IFDIR|0755, now))
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	name := "."
	for _, dir := range parts[:len(parts)-1] {
		name += "/" + dir
		m.add(syntheticDir(name, os.ModeDir|0755, syscall.S_IFDIR|0755, now))
	}
	n, err := statNode(name+"/"+parts[len(parts)-1], src, info)
	if err != nil {
		return nil, err
	}
	m.add(n)
	return m.finish(), nil
}

func scanBundleAt(bundle, payload string) (*manifest, error) {
	return scanBundleAtSession(bundle, payload, nil)
}

func scanBundleAtSession(bundle, payload string, sess *ArchiveSession) (*manifest, error) {
	if sess == nil {
		sess = NewArchiveSession()
	}
	resolved, err := resolveAppSourceSession(bundle, sess)
	if err != nil {
		return nil, err
	}
	m := &manifest{dmgs: sess.dmgs, xips: sess.xips, aeas: sess.aeas, sess: sess}
	clean := resolved
	if _, _, ok := SplitArchive(resolved); !ok {
		clean = filepath.Clean(resolved)
	}
	if err := m.walk(clean, payload, false); err != nil {
		return nil, err
	}
	return m.finish(), nil
}

func scanAssembled(sources []Source) (*manifest, error) {
	return scanAssembledSession(sources, nil)
}

func scanAssembledSession(sources []Source, sess *ArchiveSession) (*manifest, error) {
	if sess == nil {
		sess = NewArchiveSession()
	}
	resolved, err := resolveAssembledSession(sources, sess)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]node)
	for i, s := range resolved {
		part, err := scanSourceAtSession(s, sess)
		if err != nil {
			return nil, err
		}
		for _, n := range part.nodes {
			n.src = i
			if err := mergeNode(byName, n); err != nil {
				return nil, err
			}
		}
	}
	now := time.Now()
	if _, ok := byName["."]; !ok {
		byName["."] = syntheticDir(".", os.ModeDir|0755, syscall.S_IFDIR|0755, now)
	}
	if err := ensureParents(byName, now); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.SortFunc(names, comparePayloadNames)
	nodes := make([]node, len(names))
	for i, name := range names {
		nodes[i] = byName[name]
		nodes[i].children = 0
	}
	regroupNodeLinks(nodes)
	m := &manifest{assembled: true, dmgs: sess.dmgs, xips: sess.xips, aeas: sess.aeas, sess: sess}
	for _, n := range nodes {
		m.add(n)
	}
	return m.finish(), nil
}

func scanSourceAt(s Source) (*manifest, error) {
	return scanSourceAtSession(s, nil)
}

func scanSourceAtSession(s Source, sess *ArchiveSession) (*manifest, error) {
	switch s.Kind {
	case SourceApp:
		if _, _, ok := SplitArchive(s.Src); ok {
			return scanBundleAtSession(s.Src, payloadName(s.Dest), sess)
		}
		info, err := os.Stat(s.Src)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s: expected a bundle directory", s.Src)
		}
		return scanBundleAtSession(s.Src, payloadName(s.Dest), sess)
	case SourceInputDir:
		info, err := os.Stat(s.Src)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s: expected a directory", s.Src)
		}
		part, err := scanDirectorySession(s.Src, true, sess)
		if err != nil {
			return nil, err
		}
		prefix := payloadName(s.Dest)
		for i := range part.nodes {
			part.nodes[i].name = remapName(part.nodes[i].name, prefix)
		}
		return part, nil
	case SourceBinary:
		rel := strings.TrimPrefix(payloadName(s.Dest), "./")
		if payloadName(s.Dest) == "." {
			return nil, fmt.Errorf("binary destination %q is not a file path", s.Dest)
		}
		return scanBinary(s.Src, rel)
	case SourceFile:
		if payloadName(s.Dest) == "." {
			return nil, fmt.Errorf("file destination %q is not a file path", s.Dest)
		}
		rel := strings.TrimPrefix(payloadName(s.Dest), "./")
		return scanFile(s.Src, rel)
	default:
		return nil, fmt.Errorf("unknown source kind %q", s.Kind)
	}
}

func remapName(name, prefix string) string {
	if prefix == "." {
		return name
	}
	if name == "." {
		return prefix
	}
	return prefix + strings.TrimPrefix(name, ".")
}

func mergeNode(byName map[string]node, n node) error {
	old, ok := byName[n.name]
	if !ok {
		byName[n.name] = n
		return nil
	}
	if old.mode.IsDir() && n.mode.IsDir() {
		if old.source == "" && n.source != "" {
			byName[n.name] = n
		}
		return nil
	}
	return fmt.Errorf("payload path %s is provided by both %s and %s", n.name, nodeOrigin(old), nodeOrigin(n))
}

func nodeOrigin(n node) string {
	if n.source != "" {
		return n.source
	}
	return "a generated directory"
}

func ensureParents(byName map[string]node, now time.Time) error {
	for name := range byName {
		for parent := parentName(name); parent != ""; parent = parentName(parent) {
			if existing, ok := byName[parent]; ok {
				if !existing.mode.IsDir() {
					return fmt.Errorf("payload path %s is a file, but %s needs it as a directory", parent, name)
				}
				continue
			}
			byName[parent] = syntheticDir(parent, os.ModeDir|0755, syscall.S_IFDIR|0755, now)
		}
	}
	return nil
}

func parentName(name string) string {
	if name == "." {
		return ""
	}
	i := strings.LastIndexByte(name, '/')
	if i <= 0 {
		return "."
	}
	return name[:i]
}

func comparePayloadNames(a, b string) int {
	if a == b {
		return 0
	}
	if a == "." {
		return -1
	}
	if b == "." {
		return 1
	}
	ap := strings.Split(strings.TrimPrefix(a, "./"), "/")
	bp := strings.Split(strings.TrimPrefix(b, "./"), "/")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] != bp[i] {
			return strings.Compare(ap[i], bp[i])
		}
	}
	return len(ap) - len(bp)
}

func regroupNodeLinks(nodes []node) {
	groups := make(map[inode]int)
	for i := range nodes {
		n := &nodes[i]
		n.group = 0
		if n.source == "" || !n.mode.IsRegular() || n.nlink <= 1 {
			continue
		}
		key := inode{n.dev, n.ino}
		if groups[key] == 0 {
			groups[key] = len(groups) + 1
		}
		n.group = groups[key]
	}
}

func syntheticDir(name string, mode os.FileMode, unix uint32, mtime time.Time) node {
	return node{name: name, mode: mode, unix: unix, mtime: mtime, src: -1}
}

func (m *manifest) finish() *manifest {
	for i := range m.nodes {
		if n := &m.nodes[i]; n.source == "" {
			// APFS reports 32 bytes per entry, including "." and "..".
			n.size = 32 * int64(n.children+2)
		}
	}
	m.sums = make([]uint32, len(m.nodes))
	m.summed = make([]bool, len(m.nodes))
	return m
}

// numberOfFiles counts payload entries as pkgbuild does: every entry, except
// the synthetic root of a component.
func (m *manifest) numberOfFiles() int {
	n := len(m.nodes)
	if m.component {
		n--
		// pkgbuild --component omits AppleDouble entries from numberOfFiles.
		for _, node := range m.nodes {
			if node.sidecar {
				n--
			}
		}
	}
	return n
}

// installKBytes estimates the installed size as pkgbuild does, counting each
// inode once by its lstat size. For --root, every object including the root
// is rounded up to 512-byte blocks and the block total halved. For
// --component, the root is synthetic and the exact byte total is divided by
// 1024. Directory sizes depend on the file system, so the estimate can vary
// between hosts.
func (m *manifest) installKBytes() int64 {
	seen := make(map[inode]bool)
	var bytes, blocks int64
	for i, n := range m.nodes {
		if m.component && i == 0 {
			continue
		}
		if n.sidecar {
			continue
		}
		if n.source != "" {
			key := inode{n.dev, n.ino}
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		bytes += n.size
		blocks += (n.size + 511) / 512
	}
	if m.component {
		return bytes / 1024
	}
	return blocks / 2
}

// contentBytes is the total size of the regular files' data, counting each
// hard-linked file once. Sidecars are not included.
func (m *manifest) contentBytes() int64 {
	var total int64
	for i, n := range m.nodes {
		if !n.sidecar && n.unix&0o170000 == 0o100000 && m.first(i) == i {
			total += n.size
		}
	}
	return total
}

// first returns the node holding a regular file's checksum: the first name
// of its hard-link group, or the node itself.
func (m *manifest) first(i int) int {
	if g := m.nodes[i].group; g != 0 {
		return m.firsts[g]
	}
	return i
}

// writePayload streams a gzip-compressed odc CPIO archive of the tree. With
// checksums, it also records each regular file's POSIX cksum for the BOM
// from the same read.
func (m *manifest) writePayload(out io.Writer, checksums bool) error {
	return m.writePayloadAs(out, checksums, false)
}

// writePayloadAs is writePayload with pbzx instead of gzip when usePbzx is set.
func (m *manifest) writePayloadAs(out io.Writer, checksums, usePbzx bool) error {
	entries := make([]c1p0.Entry, len(m.nodes))
	for i, n := range m.nodes {
		entries[i] = c1p0.Entry{Name: n.name, Mode: n.unix, MTime: n.mtime.Unix(), Target: n.target, UID: n.uid, GID: n.gid}
		if n.sidecar {
			entries[i].Size, entries[i].NLink, entries[i].Sidecar = n.size, n.nlink, true
			entries[i].UID, entries[i].GID = 0, 0
			if n.group != 0 {
				entries[i].Inode = uint64(n.group)
			}
			continue
		}
		if n.mode.IsRegular() {
			entries[i].Size, entries[i].Inode = n.size, uint64(n.group)
		}
	}
	var z io.WriteCloser
	var err error
	if usePbzx {
		z, err = pbzx.NewWriter(out)
	} else {
		z, err = newParallelGzip(out, gzip.DefaultCompression)
	}
	if err != nil {
		return err
	}
	Tracef("payload entries=%d", len(m.nodes))
	_, err = c1p0.WritePackageArchive(z, entries, func(i int) (io.ReadCloser, error) {
		owner := m.first(i)
		return m.open(i, owner, checksums && !m.summed[owner])
	})
	return errors.Join(err, z.Close())
}

type sourceFile struct {
	*os.File
	m     *manifest
	n     *node
	owner int
	sum   *gobom.Cksum
}

func (m *manifest) open(i, owner int, sum bool) (io.ReadCloser, error) {
	n := &m.nodes[i]
	if n.sidecar {
		return io.NopCloser(bytes.NewReader(n.data)), nil
	}
	if n.image != "" {
		if err := unchangedArchive(m, n.image); err != nil {
			return nil, err
		}
		data, err := readArchiveNode(m, *n)
		if err != nil {
			return nil, err
		}
		r := &dmgFile{data: data, m: m, n: n, owner: owner}
		if sum {
			r.sum = new(gobom.Cksum)
		}
		return r, nil
	}
	f, err := os.OpenFile(n.source, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	s := &sourceFile{File: f, m: m, n: n, owner: owner}
	if err := s.check(true); err != nil {
		f.Close()
		return nil, err
	}
	if sum {
		s.sum = new(gobom.Cksum)
	}
	return s, nil
}

// check rejects a file replaced or modified since the tree was scanned.
func (s *sourceFile) check(identity bool) error {
	info, err := s.Stat()
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if identity && (uint64(stat.Dev) != s.n.dev || uint64(stat.Ino) != s.n.ino) ||
		!info.Mode().IsRegular() || info.Size() != s.n.size || !info.ModTime().Equal(s.n.mtime) {
		return fmt.Errorf("%s: changed while packaging", s.n.source)
	}
	return nil
}

func (s *sourceFile) Read(p []byte) (int, error) {
	n, err := s.File.Read(p)
	if s.sum != nil {
		s.sum.Write(p[:n])
	}
	return n, err
}

type dmgFile struct {
	data  []byte
	off   int
	m     *manifest
	n     *node
	owner int
	sum   *gobom.Cksum
}

func unchangedArchive(m *manifest, image string) error {
	if _, _, ok := SplitXIP(image); ok {
		if m.xips != nil {
			return m.xips.unchanged(image)
		}
		return nil
	}
	if _, _, ok := SplitAEA(image); ok {
		if m.aeas != nil {
			return m.aeas.unchanged(image)
		}
		return nil
	}
	if m.dmgs != nil {
		return m.dmgs.unchanged(image)
	}
	return nil
}

func readArchiveNode(m *manifest, n node) ([]byte, error) {
	if _, _, ok := SplitXIP(n.image); ok {
		if m.xips != nil {
			x, err := m.xips.archive(n.image)
			if err != nil {
				return nil, err
			}
			return x.ReadFile(n.inner)
		}
		return readXIPFile(n)
	}
	if _, _, ok := SplitAEA(n.image); ok {
		if m.aeas != nil {
			a, err := m.aeas.archive(n.image)
			if err != nil {
				return nil, err
			}
			return a.ReadFile(n.inner)
		}
		return readAEAFile(n)
	}
	return readDMGNode(m, n)
}

func readDMGNode(m *manifest, n node) ([]byte, error) {
	if m.dmgs != nil {
		vol, err := m.dmgs.volume(n.image)
		if err != nil {
			return nil, err
		}
		return vol.ReadFile(n.inner)
	}
	return readDMGFile(n)
}

func (s *dmgFile) Read(p []byte) (int, error) {
	if s.off >= len(s.data) {
		return 0, io.EOF
	}
	n := copy(p, s.data[s.off:])
	s.off += n
	if s.sum != nil {
		s.sum.Write(p[:n])
	}
	return n, nil
}

func (s *dmgFile) Close() error {
	if err := unchangedArchive(s.m, s.n.image); err != nil {
		return err
	}
	if s.sum != nil {
		s.m.sums[s.owner], s.m.summed[s.owner] = s.sum.Sum32(), true
	}
	return nil
}

func (s *sourceFile) Close() error {
	err := s.check(false)
	if err == nil && s.sum != nil {
		s.m.sums[s.owner], s.m.summed[s.owner] = s.sum.Sum32(), true
	}
	return errors.Join(err, s.File.Close())
}

// bomEntries describes the tree for gobom after writePayload has recorded
// the checksums. Unset owners are root:wheel. A component's root has mode 0,
// so Installer leaves the install location's permissions alone. Assembled
// packages record generated ancestor directories as 40755, matching
// pkgbuild --root.
func (m *manifest) bomEntries() ([]gobom.Entry, error) {
	entries := make([]gobom.Entry, len(m.nodes))
	for i, n := range m.nodes {
		e := gobom.Entry{BOMEntry: gobom.BOMEntry{
			Path: n.name, Mode: uint16(n.unix), ModTime: uint32(n.mtime.Unix()), LinkName: n.target,
			UID: n.uid, GID: n.gid,
		}}
		switch {
		case n.sidecar:
			e.Type, e.Mode, e.Sidecar = gobom.TypeFile, uint16(n.owner), true
			e.UID, e.GID, e.ModTime, e.Size, e.Checksum = 0, 0, 0, 0, 0
		case n.mode.IsDir():
			e.Type = gobom.TypeDir
		case n.mode.IsRegular():
			owner := m.first(i)
			if !m.summed[owner] {
				return nil, fmt.Errorf("%s: no checksum recorded", n.name)
			}
			e.Type, e.Size, e.Checksum, e.Inode = gobom.TypeFile, uint64(n.size), m.sums[owner], uint64(n.group)
		default:
			e.Type = gobom.TypeLink
		}
		entries[i] = e
	}
	for i := range entries {
		if m.zeroRoot() && i == 0 {
			entries[i].Mode = 0
			entries[i].UID, entries[i].GID = 0, 0
		}
	}
	return entries, nil
}

// owners lists the payload and BOM owner of every non-sidecar entry.
func (m *manifest) owners() map[string]gobom.Owner {
	out := make(map[string]gobom.Owner, len(m.nodes))
	for i, n := range m.nodes {
		if n.sidecar {
			continue
		}
		owner := gobom.Owner{UID: n.uid, GID: n.gid}
		if m.zeroRoot() && i == 0 {
			owner = gobom.Owner{}
		}
		out[n.name] = owner
	}
	return out
}

// preservedPaths lists directories whose BOM mode is 0 so Installer leaves
// an existing directory's permissions and owner alone.
func (m *manifest) preservedPaths() []string {
	if m.zeroRoot() {
		return []string{"."}
	}
	return nil
}

// stage materialises the tree at dst for tools that need a real directory,
// such as mkbom. Modes, times, symlinks and hard links are preserved.
func (m *manifest) stage(dst string) error {
	type directory struct {
		path  string
		mode  os.FileMode
		mtime time.Time
	}
	var dirs []directory
	for i, n := range m.nodes {
		dest := filepath.Join(dst, filepath.FromSlash(n.name))
		switch {
		case n.sidecar:
			if err := os.WriteFile(dest, n.data, 0644); err != nil {
				return err
			}
		case n.mode.IsDir():
			dirs = append(dirs, directory{dest, n.mode, n.mtime})
			if err := os.Mkdir(dest, 0700); err != nil {
				return err
			}
		case n.mode&os.ModeSymlink != 0:
			if err := os.Symlink(n.target, dest); err != nil {
				return err
			}
			if err := setSymlinkMode(dest, n.mode); err != nil {
				return err
			}
			if err := setSymlinkTime(dest, n.mtime); err != nil {
				return err
			}
		case m.first(i) != i:
			first := filepath.Join(dst, filepath.FromSlash(m.nodes[m.first(i)].name))
			if err := os.Link(first, dest); err != nil {
				return err
			}
		default:
			if n.image != "" {
				data, err := readArchiveNode(m, n)
				if err != nil {
					return err
				}
				if err := os.WriteFile(dest, data, 0600); err != nil {
					return err
				}
				if err := setMode(dest, n.mode); err != nil {
					return err
				}
				if err := os.Chtimes(dest, n.mtime, n.mtime); err != nil {
					return err
				}
				continue
			}
			if err := copyFile(n.source, dest, n.mode, n.mtime); err != nil {
				return err
			}
		}
	}
	// Keep every parent writable until all files and hard links are in place,
	// and set directory times after their contents stop changing.
	for _, dir := range slices.Backward(dirs) {
		if err := setMode(dir.path, dir.mode); err != nil {
			return err
		}
		if err := os.Chtimes(dir.path, dir.mtime, dir.mtime); err != nil {
			return err
		}
	}
	return nil
}

// bundles infers bundle components the way pkgbuild does. A directory below
// the root is a bundle if Contents/Info.plist, Resources/Info.plist or
// Info.plist holds a CFBundleIdentifier. A plist reached through a symlink
// is attributed to the first directory that finds it, so a framework is
// recorded once. Nested bundles are recorded but receive no upgrade rules.
func (m *manifest) bundles() ([]Bundle, error) {
	var bundles []Bundle
	seen := make(map[string]bool)
	skip := make(map[string]bool) // support directories of found bundles
	var parents []string
	for _, n := range m.nodes[1:] {
		if !n.mode.IsDir() || n.source == "" {
			continue
		}
		for len(parents) > 0 && !strings.HasPrefix(n.name, parents[len(parents)-1]+"/") {
			parents = parents[:len(parents)-1]
		}
		if skip[n.name] {
			continue
		}
		for _, sub := range []string{"Contents", "Resources", ""} {
			var info BundleInfo
			var err error
			real := ""
			if n.image != "" {
				plist := pathJoinVol(n.inner, sub, "Info.plist")
				data, readErr := readArchiveNode(m, node{image: n.image, inner: plist})
				if readErr != nil {
					continue
				}
				info, err = parseInfoPlistBytes(plist, data)
				real = n.image + ":" + plist
			} else {
				plist := filepath.Join(n.source, sub, "Info.plist")
				if st, statErr := os.Stat(plist); statErr != nil || !st.Mode().IsRegular() {
					continue
				}
				real, err = filepath.EvalSymlinks(plist)
				if err != nil || seen[real] {
					continue
				}
				info, err = readInfoPlist(plist)
			}
			if err != nil || info.Identifier == "" || seen[real] {
				continue
			}
			seen[real] = true
			if sub != "" {
				skip[n.name+"/"+sub] = true
			}
			bundles = append(bundles, Bundle{Path: n.name, BundleInfo: info, Nested: len(parents) > 0})
			parents = append(parents, n.name)
			break
		}
	}
	return bundles, nil
}
