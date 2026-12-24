package pkg

import (
	"bytes"
	"encoding/xml"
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

	"github.com/virtualpeter/c1p0"
	"github.com/virtualpeter/pbzx"
	"github.com/virtualpeter/xardoz"
)

// IsXIP reports whether path looks like an Apple .xip archive.
func IsXIP(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".xip")
}

// SplitXIP splits a source of the form Archive.xip or Archive.xip:Inner/Path.
func SplitXIP(src string) (archive, inner string, ok bool) {
	if src == "" {
		return "", "", false
	}
	if raw, inner, ok := SplitRemote(src); ok {
		if remoteExt(raw) == ".xip" {
			return raw, inner, true
		}
		return "", "", false
	}
	if IsXIP(src) {
		return src, "", true
	}
	for i := 0; i < len(src); i++ {
		if src[i] != ':' {
			continue
		}
		left, right := src[:i], src[i+1:]
		if left != "" && IsXIP(left) {
			return left, strings.TrimPrefix(right, "/"), true
		}
	}
	return "", "", false
}

// SplitArchive splits a DMG, XIP or AEA source of the form Archive or Archive:Inner/Path.
func SplitArchive(src string) (archive, inner string, ok bool) {
	if archive, inner, ok = SplitDMG(src); ok {
		return archive, inner, true
	}
	if archive, inner, ok = SplitXIP(src); ok {
		return archive, inner, true
	}
	return SplitAEA(src)
}

// XIPInfo is one indexed member of a .xip archive.
type XIPInfo struct {
	Name    string
	Mode    os.FileMode
	Size    int64
	ModTime time.Time
	Nlink   uint32
	LinkID  uint64
	UID     uint32
	GID     uint32
}

// XIP is an opened Apple .xip archive. The cpio payload is indexed in
// memory. Sparse reads decode xz chunks on demand; Spill writes the decoded
// payload to a temp file so later reads can seek.
type XIP struct {
	path        string
	xar         *xardoz.Archive
	content     io.ReaderAt
	chunks      []pbzx.Chunk
	starts      []int64
	decoded     int64
	wantSize    int64
	entries     map[string]*xipEntry
	kids        map[string][]string
	cache       map[int][]byte
	order       []int
	payload     *os.File
	payloadPath string
	mu          sync.Mutex
}

type xipEntry struct {
	info    XIPInfo
	unix    uint32
	target  string
	dataOff int64
}

// OpenXIP opens path, verifies the XAR table of contents, and indexes the
// odc payload without writing it to disk.
func OpenXIP(name string) (*XIP, error) {
	return openXIP(name, false)
}

// OpenXIPSpill indexes name and writes the decoded payload to a temp file
// during that same pass. Close removes the temp file.
func OpenXIPSpill(name string) (*XIP, error) {
	return openXIP(name, true)
}

// openXIP indexes name. If spill is set, the decoded payload is written to a
// temp file during that same pass.
func openXIP(name string, spill bool) (*XIP, error) {
	xar, err := xardoz.Open(name)
	if err != nil {
		return nil, err
	}
	x := &XIP{
		path: name, xar: xar,
		entries: map[string]*xipEntry{}, kids: map[string][]string{},
		cache: map[int][]byte{},
	}
	if err := x.load(spill); err != nil {
		_ = x.Close()
		return nil, err
	}
	Tracef("open xip %s entries=%d spill=%v", name, len(x.entries), spill)
	return x, nil
}

// Close releases the archive and removes any spilled payload file.
func (x *XIP) Close() error {
	if x == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	var err error
	if x.payload != nil {
		err = x.payload.Close()
		if rmErr := os.Remove(x.payloadPath); err == nil {
			err = rmErr
		}
		x.payload, x.payloadPath = nil, ""
	}
	if x.xar != nil {
		err = errors.Join(err, x.xar.Close())
		x.xar = nil
	}
	x.cache, x.order = nil, nil
	return err
}

// Spill writes the decoded odc payload to a temp file if it is not already
// there. Later ReadFile calls seek that file instead of decoding xz chunks.
func (x *XIP) Spill() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.spillLocked()
}

func (x *XIP) spillLocked() error {
	if x.payload != nil {
		return nil
	}
	if x.xar == nil {
		return fmt.Errorf("%s: archive is closed", x.path)
	}
	Tracef("spill xip start %s", x.path)
	rc, err := x.xar.Open("Content")
	if err != nil {
		return err
	}
	defer rc.Close()
	pr, err := pbzx.NewReader(rc)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "crate-xip-*")
	if err != nil {
		return err
	}
	n, err := io.Copy(f, pr)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	if n != x.decoded {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return fmt.Errorf("%s: spilled %d bytes, indexed %d", x.path, n, x.decoded)
	}
	x.payload, x.payloadPath = f, f.Name()
	x.cache, x.order = nil, nil
	Tracef("spill xip finish %s bytes=%d", x.path, n)
	return nil
}

func (x *XIP) load(spill bool) error {
	if meta, err := x.xar.ReadFile("Metadata"); err == nil {
		x.wantSize = metadataSize(meta)
	} else if _, ok := x.xar.Lookup("Metadata"); ok {
		return err
	}
	rc, err := x.xar.Open("Content")
	if err != nil {
		return err
	}
	pr, err := pbzx.NewReader(rc)
	if err != nil {
		rc.Close()
		return err
	}
	var r io.Reader = pr
	if spill {
		Tracef("spill xip start %s", x.path)
		f, err := os.CreateTemp("", "crate-xip-*")
		if err != nil {
			rc.Close()
			return err
		}
		x.payload, x.payloadPath = f, f.Name()
		r = io.TeeReader(pr, f)
	}
	if err := x.index(r); err != nil {
		rc.Close()
		return err
	}
	rest := io.Writer(io.Discard)
	if x.payload != nil {
		rest = x.payload
	}
	if _, err := io.Copy(rest, pr); err != nil {
		rc.Close()
		return err
	}
	x.decoded = int64(pr.Decoded())
	if err := rc.Close(); err != nil {
		return err
	}
	if x.wantSize > 0 && x.decoded != x.wantSize {
		return fmt.Errorf("%s: decoded %d bytes, Metadata says %d", x.path, x.decoded, x.wantSize)
	}
	content, n, err := x.xar.StoredReaderAt("Content")
	if err != nil {
		return err
	}
	_, chunks, err := pbzx.ScanChunks(content, n)
	if err != nil {
		return err
	}
	x.content, x.chunks = content, chunks
	x.starts = make([]int64, len(chunks)+1)
	for i, c := range chunks {
		x.starts[i+1] = x.starts[i] + int64(c.Uncompressed)
	}
	if x.starts[len(chunks)] != x.decoded {
		return fmt.Errorf("%s: chunk table covers %d bytes, decoded %d", x.path, x.starts[len(chunks)], x.decoded)
	}
	if spill {
		Tracef("spill xip finish %s bytes=%d", x.path, x.decoded)
	}
	return nil
}

func (x *XIP) index(r io.Reader) error {
	cr := c1p0.NewReader(r)
	for {
		h, err := cr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name, err := cleanCpioName(h.Name)
		if err != nil {
			return err
		}
		e := &xipEntry{
			unix: h.Mode, dataOff: cr.BodyOffset(),
			info: XIPInfo{
				Name: path.Base(name), Mode: modeFromUnix(h.Mode), Size: h.Size,
				ModTime: time.Unix(h.MTime, 0), Nlink: h.NLink,
				LinkID: h.Dev<<18 | h.Ino, UID: h.UID, GID: h.GID,
			},
		}
		if name == "/" {
			e.info.Name = "/"
		}
		switch {
		case h.IsDir():
			e.info.Size = 0
		case h.IsSymlink():
			body, err := io.ReadAll(cr)
			if err != nil {
				return err
			}
			e.target = string(body)
		case h.IsRegular():
		default:
			return fmt.Errorf("%s: unsupported file type %#o", h.Name, h.Mode)
		}
		if _, ok := x.entries[name]; ok {
			return fmt.Errorf("%s: duplicate path %s", x.path, name)
		}
		x.entries[name] = e
		if name != "/" {
			parent := path.Dir(name)
			x.kids[parent] = append(x.kids[parent], name)
		}
	}
	if _, ok := x.entries["/"]; !ok {
		return fmt.Errorf("%s: cpio archive has no root", x.path)
	}
	for parent := range x.kids {
		sort.Strings(x.kids[parent])
	}
	return nil
}

func cleanCpioName(name string) (string, error) {
	name = strings.TrimPrefix(name, "./")
	if name == "." || name == "" {
		return "/", nil
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "/../") || strings.HasSuffix(name, "/..") || name == ".." {
		return "", fmt.Errorf("c1p0: unsafe path %q", name)
	}
	return "/" + path.Clean(name), nil
}

func metadataSize(meta []byte) int64 {
	var n int64
	dec := xml.NewDecoder(bytes.NewReader(meta))
	for {
		tok, err := dec.Token()
		if err != nil {
			return n
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if dec.DecodeElement(&key, &start) != nil || key != "UncompressedSize" {
			continue
		}
		tok, err = dec.Token()
		if err != nil {
			return n
		}
		start, ok = tok.(xml.StartElement)
		if !ok || start.Name.Local != "integer" {
			return n
		}
		if dec.DecodeElement(&n, &start) != nil {
			return 0
		}
		return n
	}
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

func xipClean(p string) string {
	p = path.Clean("/" + strings.TrimPrefix(p, "/"))
	if p == "." {
		return "/"
	}
	return p
}

// Lstat returns metadata for path inside the archive.
func (x *XIP) Lstat(p string) (XIPInfo, error) {
	e, ok := x.entries[xipClean(p)]
	if !ok {
		return XIPInfo{}, fmt.Errorf("%s: %s not found", x.path, p)
	}
	return e.info, nil
}

// ReadDir lists a directory.
func (x *XIP) ReadDir(p string) ([]XIPInfo, error) {
	p = xipClean(p)
	e, ok := x.entries[p]
	if !ok {
		return nil, fmt.Errorf("%s: %s not found", x.path, p)
	}
	if !e.info.Mode.IsDir() {
		return nil, fmt.Errorf("%s: %s is not a directory", x.path, p)
	}
	var out []XIPInfo
	for _, child := range x.kids[p] {
		out = append(out, x.entries[child].info)
	}
	return out, nil
}

// Apps returns top-level .app bundles.
func (x *XIP) Apps() ([]string, error) {
	var apps []string
	for _, child := range x.kids["/"] {
		e := x.entries[child]
		if e.info.Mode.IsDir() && strings.HasSuffix(e.info.Name, ".app") {
			apps = append(apps, child)
		}
	}
	return apps, nil
}

// Readlink returns a symlink target.
func (x *XIP) Readlink(p string) (string, error) {
	e, ok := x.entries[xipClean(p)]
	if !ok {
		return "", fmt.Errorf("%s: %s not found", x.path, p)
	}
	if e.info.Mode&os.ModeSymlink == 0 {
		return "", fmt.Errorf("%s: %s is not a symlink", x.path, p)
	}
	return e.target, nil
}

// ReadFile returns a regular file's contents.
func (x *XIP) ReadFile(p string) ([]byte, error) {
	e, ok := x.entries[xipClean(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %s not found", x.path, p)
	}
	if !e.info.Mode.IsRegular() {
		return nil, fmt.Errorf("%s: %s is not a regular file", x.path, p)
	}
	return x.readAt(e.dataOff, e.info.Size)
}

func (x *XIP) readAt(off, n int64) ([]byte, error) {
	if n == 0 {
		return []byte{}, nil
	}
	if off < 0 || n < 0 || off+n > x.decoded {
		return nil, fmt.Errorf("%s: read past end of payload", x.path)
	}
	x.mu.Lock()
	payload := x.payload
	x.mu.Unlock()
	if payload != nil {
		out := make([]byte, n)
		if _, err := payload.ReadAt(out, off); err != nil {
			return nil, err
		}
		return out, nil
	}
	out := make([]byte, 0, n)
	for n > 0 {
		i := x.chunkIndex(off)
		chunk, err := x.chunk(i)
		if err != nil {
			return nil, err
		}
		start := off - x.starts[i]
		take := int64(len(chunk)) - start
		if take > n {
			take = n
		}
		out = append(out, chunk[start:start+take]...)
		off += take
		n -= take
	}
	return out, nil
}

func (x *XIP) chunkIndex(off int64) int {
	lo, hi := 0, len(x.chunks)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if x.starts[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

func (x *XIP) chunk(i int) ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if data, ok := x.cache[i]; ok {
		return data, nil
	}
	data, err := pbzx.DecodeChunkAt(x.content, x.chunks[i])
	if err != nil {
		return nil, fmt.Errorf("%s: chunk %d: %w", x.path, i, err)
	}
	x.cache[i] = data
	x.order = append(x.order, i)
	for len(x.order) > 4 {
		old := x.order[0]
		x.order = x.order[1:]
		delete(x.cache, old)
	}
	return data, nil
}

// Xattrs returns AppleDouble attributes stored beside path, if any.
func (x *XIP) Xattrs(p string) (map[string][]byte, error) {
	p = xipClean(p)
	side := path.Join(path.Dir(p), "._"+path.Base(p))
	if p == "/" {
		side = "/._."
	}
	e, ok := x.entries[side]
	if !ok || !e.info.Mode.IsRegular() {
		return nil, nil
	}
	data, err := x.ReadFile(side)
	if err != nil {
		return nil, err
	}
	return decodeAppleDouble(data)
}

// Verify checks that every member can be read.
func (x *XIP) Verify() error {
	if err := x.Spill(); err != nil {
		return err
	}
	for name, e := range x.entries {
		switch {
		case e.info.Mode.IsDir():
			if _, err := x.ReadDir(name); err != nil {
				return err
			}
		case e.info.Mode&os.ModeSymlink != 0:
			if _, err := x.Readlink(name); err != nil {
				return err
			}
		case e.info.Mode.IsRegular():
			data, err := x.ReadFile(name)
			if err != nil {
				return err
			}
			if int64(len(data)) != e.info.Size {
				return fmt.Errorf("%s: %s: read %d bytes, want %d", x.path, name, len(data), e.info.Size)
			}
		}
	}
	return nil
}

// Extract writes path to dest.
func (x *XIP) Extract(src, dest string) error {
	if err := x.Spill(); err != nil {
		return err
	}
	src = xipClean(src)
	e, ok := x.entries[src]
	if !ok {
		return fmt.Errorf("%s: %s not found", x.path, src)
	}
	return x.extract(src, dest, e, map[uint64]string{})
}

func (x *XIP) extract(src, dest string, e *xipEntry, linked map[uint64]string) error {
	switch {
	case e.info.Mode.IsDir():
		if err := os.MkdirAll(dest, e.info.Mode.Perm()); err != nil {
			return err
		}
		for _, child := range x.kids[src] {
			if err := x.extract(child, filepath.Join(dest, x.entries[child].info.Name), x.entries[child], linked); err != nil {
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
		data, err := x.ReadFile(src)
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
