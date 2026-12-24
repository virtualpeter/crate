package pkg

import (
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
)

type aeaCache struct {
	mu   sync.Mutex
	arcs map[string]*AEA
	stat map[string]dmgStat
}

func newAEACache() *aeaCache {
	return &aeaCache{arcs: map[string]*AEA{}, stat: map[string]dmgStat{}}
}

func (c *aeaCache) archive(name string) (*AEA, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.arcs[name]; ok {
		return a, nil
	}
	a, err := OpenAEASpill(name)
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

func (c *aeaCache) unchanged(name string) error {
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

func (c *aeaCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.arcs {
		_ = a.Close()
	}
	c.arcs = map[string]*AEA{}
}

func (m *manifest) walkAEA(archive, inner, prefix string, filter bool) error {
	if m.aeas == nil {
		m.aeas = newAEACache()
	}
	a, err := m.aeas.archive(archive)
	if err != nil {
		return err
	}
	Tracef("spill aea %s", archive)
	if err := a.Spill(); err != nil {
		return err
	}
	root := "/" + strings.TrimPrefix(inner, "/")
	if inner == "" {
		root = "/"
	}
	info, err := a.Lstat(root)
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
		st, err := a.Lstat(volPath)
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
			target, err := a.Readlink(volPath)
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
		attrs, err := a.Xattrs(volPath)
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
		entries, err := a.ReadDir(volPath)
		if err != nil {
			return err
		}
		for _, e := range entries {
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
	Tracef("walk aea %s entries=%d", archive, len(m.nodes)-before)
	return nil
}

func readAEAFile(n node) ([]byte, error) {
	cache := newAEACache()
	defer cache.close()
	a, err := cache.archive(n.image)
	if err != nil {
		return nil, err
	}
	return a.ReadFile(n.inner)
}

func aeaXattrs(n node) (map[string][]byte, error) {
	if n.xattrsSet {
		return dropSkippedXattrs(n.xattrs), nil
	}
	cache := newAEACache()
	defer cache.close()
	a, err := cache.archive(n.image)
	if err != nil {
		return nil, err
	}
	attrs, err := a.Xattrs(n.inner)
	return dropSkippedXattrs(attrs), err
}
