package pkg

import (
	"fmt"
	"hash/fnv"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/virtualpeter/koly"
)

func (m *manifest) walkDMG(image, inner, prefix string, filter bool) error {
	if m.dmgs == nil {
		m.dmgs = newDMGCache()
	}
	vol, err := m.dmgs.volume(image)
	if err != nil {
		return err
	}
	root := "/" + strings.TrimPrefix(inner, "/")
	if inner == "" {
		root = "/"
	}
	info, err := vol.Lstat(root)
	if err != nil {
		return err
	}
	if prefix != "." && !info.IsDir() {
		return fmt.Errorf("%s: expected a directory", image+":"+inner)
	}
	groups := make(map[inode]int)
	for _, n := range m.nodes {
		if n.group != 0 {
			groups[inode{n.dev, n.ino}] = n.group
		}
	}
	dev := dmgDev(image)
	var walk func(volPath, payload string) error
	walk = func(volPath, payload string) error {
		st, err := vol.Lstat(volPath)
		if err != nil {
			return err
		}
		if filter && payload != prefix && excludedName(st.Name, st.IsDir()) {
			return nil
		}
		n := node{
			name: payload, source: image + ":" + strings.TrimPrefix(volPath, "/"),
			mode: st.Mode, unix: unixFromMode(st.Mode), mtime: st.ModTime,
			size: st.Size, dev: dev, ino: st.LinkID, nlink: st.Nlink,
			image: image, inner: volPath,
		}
		if st.Mode&os.ModeSymlink != 0 {
			target, err := vol.Readlink(volPath)
			if err != nil {
				return err
			}
			n.target = target
		} else if !st.IsDir() && !st.Mode.IsRegular() {
			return fmt.Errorf("%s: unsupported file type %s", n.source, st.Mode.Type())
		}
		if st.Mode.IsRegular() && st.Nlink > 1 {
			key := inode{n.dev, n.ino}
			if groups[key] == 0 {
				groups[key] = len(groups) + 1
			}
			n.group = groups[key]
		}
		attrs, err := vol.Xattrs(volPath)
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
		if !st.IsDir() {
			return nil
		}
		entries, err := vol.ReadDir(volPath)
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
	Tracef("walk dmg %s entries=%d", image, len(m.nodes)-before)
	return nil
}

func pathJoinVol(inner, sub, file string) string {
	p := inner
	if p == "" {
		p = "/"
	}
	if sub != "" {
		p = path.Join(p, sub)
	}
	return path.Join(p, file)
}

func dmgDev(image string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(image))
	return h.Sum64()
}

func unixFromMode(mode os.FileMode) uint32 {
	unix := uint32(mode.Perm())
	switch {
	case mode.IsDir():
		unix |= syscall.S_IFDIR
	case mode&os.ModeSymlink != 0:
		unix |= syscall.S_IFLNK
	default:
		unix |= syscall.S_IFREG
	}
	if mode&os.ModeSetuid != 0 {
		unix |= 04000
	}
	if mode&os.ModeSetgid != 0 {
		unix |= 02000
	}
	if mode&os.ModeSticky != 0 {
		unix |= 01000
	}
	return unix
}

func excludedName(name string, dir bool) bool {
	return excluded(staticEntry{name: name, dir: dir})
}

type staticEntry struct {
	name string
	dir  bool
}

func (e staticEntry) Name() string { return e.name }
func (e staticEntry) IsDir() bool  { return e.dir }

func readDMGFile(n node) ([]byte, error) {
	cache := newDMGCache()
	defer cache.close()
	vol, err := cache.volume(n.image)
	if err != nil {
		return nil, err
	}
	return vol.ReadFile(n.inner)
}

func dmgXattrs(n node) (map[string][]byte, error) {
	cache := newDMGCache()
	defer cache.close()
	vol, err := cache.volume(n.image)
	if err != nil {
		return nil, err
	}
	if n.xattrsSet {
		return dropSkippedXattrs(n.xattrs), nil
	}
	attrs, err := vol.Xattrs(n.inner)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for k, v := range attrs {
		if SkipXattr(k) {
			continue
		}
		out[k] = v
	}
	return dropSkippedXattrs(out), nil
}

var _ = koly.Info{}
