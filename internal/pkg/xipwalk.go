package pkg

import (
	"fmt"
	"hash/fnv"
	"os"
	"path"
	"strings"
	"sync"
)

type xipCache struct {
	mu   sync.Mutex
	arcs map[string]*XIP
	stat map[string]dmgStat
}

func newXIPCache() *xipCache {
	return &xipCache{arcs: map[string]*XIP{}, stat: map[string]dmgStat{}}
}

func (c *xipCache) archive(name string) (*XIP, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.arcs[name]; ok {
		return a, nil
	}
	a, err := openXIP(name, true)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(name)
	if err != nil {
		a.Close()
		return nil, err
	}
	c.arcs[name] = a
	c.stat[name] = dmgStat{size: st.Size(), mtime: st.ModTime().UnixNano()}
	return a, nil
}

func (c *xipCache) unchanged(name string) error {
	st, err := os.Stat(name)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	want, ok := c.stat[name]
	if !ok {
		return nil
	}
	if st.Size() != want.size || st.ModTime().UnixNano() != want.mtime {
		return fmt.Errorf("%s: changed while packaging", name)
	}
	return nil
}

func (c *xipCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.arcs {
		_ = a.Close()
	}
	c.arcs = map[string]*XIP{}
}

func (m *manifest) walkXIP(archive, inner, prefix string, filter bool) error {
	if m.xips == nil {
		m.xips = newXIPCache()
	}
	x, err := m.xips.archive(archive)
	if err != nil {
		return err
	}
	Tracef("spill xip %s", archive)
	if err := x.Spill(); err != nil {
		return err
	}
	root := "/" + strings.TrimPrefix(inner, "/")
	if inner == "" {
		root = "/"
	}
	info, err := x.Lstat(root)
	if err != nil {
		return err
	}
	if prefix != "." && !info.Mode.IsDir() {
		return fmt.Errorf("%s: expected a directory", archive+":"+inner)
	}
	groups := make(map[inode]int)
	for _, n := range m.nodes {
		if n.group != 0 {
			groups[inode{n.dev, n.ino}] = n.group
		}
	}
	dev := xipDev(archive)
	var walk func(volPath, payload string) error
	walk = func(volPath, payload string) error {
		st, err := x.Lstat(volPath)
		if err != nil {
			return err
		}
		if filter && payload != prefix && excludedName(st.Name, st.Mode.IsDir()) {
			return nil
		}
		n := node{
			name: payload, source: archive + ":" + strings.TrimPrefix(volPath, "/"),
			mode: st.Mode, unix: unixFromMode(st.Mode), mtime: st.ModTime,
			size: st.Size, dev: dev, ino: st.LinkID, nlink: st.Nlink,
			image: archive, inner: volPath, uid: st.UID, gid: st.GID,
		}
		if st.Mode&os.ModeSymlink != 0 {
			target, err := x.Readlink(volPath)
			if err != nil {
				return err
			}
			n.target = target
		} else if !st.Mode.IsDir() && !st.Mode.IsRegular() {
			return fmt.Errorf("%s: unsupported file type %s", n.source, st.Mode.Type())
		}
		if st.Mode.IsRegular() && st.Nlink > 1 {
			key := inode{n.dev, n.ino}
			if groups[key] == 0 {
				groups[key] = len(groups) + 1
			}
			n.group = groups[key]
		}
		attrs, err := x.Xattrs(volPath)
		if err != nil {
			return err
		}
		n.xattrs = map[string][]byte{}
		for k, v := range attrs {
			if SkipXattr(k) {
				continue
			}
			n.xattrs[k] = v
		}
		n.xattrsSet = true
		m.add(n)
		if !st.Mode.IsDir() {
			return nil
		}
		entries, err := x.ReadDir(volPath)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, "._") {
				continue
			}
			childVol := path.Join(volPath, e.Name)
			if volPath == "/" {
				childVol = "/" + e.Name
			}
			childPay := payload + "/" + e.Name
			if err := walk(childVol, childPay); err != nil {
				return err
			}
		}
		return nil
	}
	before := len(m.nodes)
	if err := walk(root, prefix); err != nil {
		return err
	}
	Tracef("walk xip %s entries=%d", archive, len(m.nodes)-before)
	return nil
}

func xipDev(archive string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(archive))
	return h.Sum64()
}

func readXIPFile(n node) ([]byte, error) {
	cache := newXIPCache()
	defer cache.close()
	x, err := cache.archive(n.image)
	if err != nil {
		return nil, err
	}
	return x.ReadFile(n.inner)
}

func xipXattrs(n node) (map[string][]byte, error) {
	if n.xattrsSet {
		return dropSkippedXattrs(n.xattrs), nil
	}
	cache := newXIPCache()
	defer cache.close()
	x, err := cache.archive(n.image)
	if err != nil {
		return nil, err
	}
	attrs, err := x.Xattrs(n.inner)
	return dropSkippedXattrs(attrs), err
}
